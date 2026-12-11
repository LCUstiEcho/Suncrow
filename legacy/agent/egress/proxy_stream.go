package egress

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
)

// StreamDialResult describes the target a proxy stream actually reached after
// policy enforcement and DNS pinning.
type StreamDialResult struct {
	Host       string
	Port       int
	ResolvedIP netip.Addr
	Bytes      int64
}

// ServeHTTPConnectStream serves one HTTP/1.1 CONNECT request from an already
// authenticated stream. It never opens a listener; the caller owns the stream
// lifetime. The CONNECT response carries X-Suncrow-Resolved-IP so the panel can
// audit the pinned address without trusting a second client-side lookup.
func ServeHTTPConnectStream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (StreamDialResult, error) {
	up, result, br, err := dialHTTPConnectStream(ctx, client, br, policy, protocol, expectHost, expectPort)
	if err != nil {
		return result, err
	}
	defer up.Close()
	result.Bytes = relayBidirectional(client, br, up)
	policy.logDecision(result.Host, result.Port, result.ResolvedIP.String(), protocol, "allow", result.Bytes)
	return result, nil
}

// ProbeHTTPConnectStream is the reachability-only variant: it establishes the
// CONNECT tunnel and reports the pinned address, then closes the upstream
// immediately. A probe must not hold a capacity slot while the target keeps an
// idle TCP session open.
func ProbeHTTPConnectStream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (StreamDialResult, error) {
	up, result, _, err := dialHTTPConnectStream(ctx, client, br, policy, protocol, expectHost, expectPort)
	if err != nil {
		return result, err
	}
	_ = up.Close()
	policy.logDecision(result.Host, result.Port, result.ResolvedIP.String(), protocol, "allow", 0)
	return result, nil
}

func dialHTTPConnectStream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (net.Conn, StreamDialResult, *bufio.Reader, error) {
	var result StreamDialResult
	var zero net.Conn
	if br == nil {
		br = bufio.NewReader(client)
	}
	req, err := http.ReadRequest(br)
	if err != nil {
		return zero, result, br, fmt.Errorf("read CONNECT: %w", err)
	}
	if req.Body != nil {
		defer req.Body.Close()
	}
	if req.Method != http.MethodConnect {
		_ = writeStreamHTTPError(client, http.StatusMethodNotAllowed, "CONNECT required")
		return zero, result, br, errors.New("proxy stream requires CONNECT")
	}
	authority := strings.TrimSpace(req.Host)
	if authority == "" {
		authority = strings.TrimSpace(req.RequestURI)
	}
	host, port, err := splitHostPortDefault(authority, 443)
	if err != nil {
		_ = writeStreamHTTPError(client, http.StatusBadRequest, "bad CONNECT host")
		return zero, result, br, fmt.Errorf("bad CONNECT host: %w", err)
	}
	if !proxyTargetMatches(host, port, expectHost, expectPort) {
		_ = writeStreamHTTPError(client, http.StatusBadRequest, "CONNECT target does not match the proxy preamble")
		return zero, result, br, errors.New("CONNECT target does not match the proxy preamble")
	}
	result.Host, result.Port = host, port
	up, addr, err := policy.DialPinned(ctx, host, port, protocol)
	if err != nil {
		status := http.StatusForbidden
		if !strings.Contains(err.Error(), "egress denied") {
			status = http.StatusBadGateway
		}
		_ = writeStreamHTTPError(client, status, err.Error())
		return zero, result, br, err
	}
	if addr.IsValid() {
		result.ResolvedIP = addr
	}

	_, err = fmt.Fprintf(client,
		"HTTP/1.1 200 Connection Established\r\n"+
			"X-Suncrow-Resolved-IP: %s\r\n"+
			"Proxy-Agent: Suncrow-Tunnel\r\n\r\n", addr.String())
	if err != nil {
		_ = up.Close()
		return zero, result, br, err
	}
	return up, result, br, nil
}

// ServeSOCKS5Stream serves one RFC 1928 SOCKS5 TCP CONNECT stream. Authentication
// is completed by the enclosing link session / reservation; BIND and UDP
// ASSOCIATE remain unsupported.
func ServeSOCKS5Stream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (StreamDialResult, error) {
	up, result, br, err := dialSOCKS5Stream(ctx, client, br, policy, protocol, expectHost, expectPort)
	if err != nil {
		return result, err
	}
	defer up.Close()
	result.Bytes = relayBidirectional(client, br, up)
	policy.logDecision(result.Host, result.Port, result.ResolvedIP.String(), protocol, "allow", result.Bytes)
	return result, nil
}

// ProbeSOCKS5Stream is the reachability-only variant of ServeSOCKS5Stream.
func ProbeSOCKS5Stream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (StreamDialResult, error) {
	up, result, _, err := dialSOCKS5Stream(ctx, client, br, policy, protocol, expectHost, expectPort)
	if err != nil {
		return result, err
	}
	_ = up.Close()
	policy.logDecision(result.Host, result.Port, result.ResolvedIP.String(), protocol, "allow", 0)
	return result, nil
}

func dialSOCKS5Stream(
	ctx context.Context,
	client net.Conn,
	br *bufio.Reader,
	policy *EgressPolicy,
	protocol string,
	expectHost string,
	expectPort int,
) (net.Conn, StreamDialResult, *bufio.Reader, error) {
	var result StreamDialResult
	var zero net.Conn
	if br == nil {
		br = bufio.NewReader(client)
	}

	ver, err := br.ReadByte()
	if err != nil || ver != 0x05 {
		return zero, result, br, errors.New("invalid SOCKS5 version")
	}
	nMethods, err := br.ReadByte()
	if err != nil {
		return zero, result, br, err
	}
	methods := make([]byte, int(nMethods))
	if _, err := io.ReadFull(br, methods); err != nil {
		return zero, result, br, err
	}
	if _, err := client.Write([]byte{0x05, 0x00}); err != nil {
		return zero, result, br, err
	}

	hdr := make([]byte, 4)
	if _, err := io.ReadFull(br, hdr); err != nil {
		return zero, result, br, err
	}
	if hdr[0] != 0x05 {
		return zero, result, br, errors.New("invalid SOCKS5 request")
	}
	if hdr[1] != 0x01 {
		_, _ = client.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return zero, result, br, errors.New("only SOCKS5 CONNECT is supported")
	}

	var host string
	switch hdr[3] {
	case 0x01:
		buf := make([]byte, 4)
		if _, err := io.ReadFull(br, buf); err != nil {
			return zero, result, br, err
		}
		ip, _ := netip.AddrFromSlice(buf)
		host = ip.String()
	case 0x03:
		n, err := br.ReadByte()
		if err != nil {
			return zero, result, br, err
		}
		buf := make([]byte, int(n))
		if _, err := io.ReadFull(br, buf); err != nil {
			return zero, result, br, err
		}
		host = string(buf)
	case 0x04:
		buf := make([]byte, 16)
		if _, err := io.ReadFull(br, buf); err != nil {
			return zero, result, br, err
		}
		ip, _ := netip.AddrFromSlice(buf)
		host = ip.String()
	default:
		_, _ = client.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return zero, result, br, errors.New("unsupported SOCKS5 address type")
	}
	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(br, portBuf); err != nil {
		return zero, result, br, err
	}
	port := int(binary.BigEndian.Uint16(portBuf))
	if !proxyTargetMatches(host, port, expectHost, expectPort) {
		_, _ = client.Write([]byte{0x05, 0x02, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return zero, result, br, errors.New("SOCKS5 target does not match the proxy preamble")
	}
	result.Host, result.Port = host, port

	up, addr, err := policy.DialPinned(ctx, host, port, protocol)
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x02, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return zero, result, br, err
	}
	if addr.IsValid() {
		result.ResolvedIP = addr
	}
	if _, err := client.Write(socks5SuccessReply(addr)); err != nil {
		_ = up.Close()
		return zero, result, br, err
	}
	return up, result, br, nil
}

func socks5SuccessReply(addr netip.Addr) []byte {
	addr = addr.Unmap()
	switch {
	case addr.Is4():
		ip := addr.As4()
		return []byte{0x05, 0x00, 0x00, 0x01, ip[0], ip[1], ip[2], ip[3], 0, 0}
	case addr.Is6():
		ip := addr.As16()
		out := make([]byte, 0, 22)
		out = append(out, 0x05, 0x00, 0x00, 0x04)
		out = append(out, ip[:]...)
		return append(out, 0, 0)
	default:
		return []byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	}
}

func proxyTargetMatches(host string, port int, expectHost string, expectPort int) bool {
	if expectHost == "" && expectPort == 0 {
		return true
	}
	if port != expectPort {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(host), strings.TrimSpace(expectHost))
}

func writeStreamHTTPError(w io.Writer, status int, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		message = http.StatusText(status)
	}
	body := message + "\n"
	_, err := fmt.Fprintf(w,
		"HTTP/1.1 %d %s\r\n"+
			"Content-Type: text/plain; charset=utf-8\r\n"+
			"Content-Length: %d\r\n"+
			"Connection: close\r\n"+
			"Proxy-Agent: Suncrow-Tunnel\r\n\r\n%s",
		status, http.StatusText(status), len(body), body)
	return err
}

func splitHostPortDefault(raw string, defaultPort int) (string, int, error) {
	if strings.Contains(raw, ":") {
		h, ps, err := net.SplitHostPort(raw)
		if err == nil {
			port, perr := strconv.Atoi(ps)
			if perr != nil {
				return "", 0, perr
			}
			return h, port, nil
		}
	}
	return strings.TrimPrefix(strings.TrimSuffix(raw, "]"), "["), defaultPort, nil
}

func relayBidirectional(client net.Conn, clientBuf io.Reader, upstream net.Conn) int64 {
	var wg sync.WaitGroup
	var c2u, u2c int64
	wg.Add(2)
	go func() {
		defer wg.Done()
		c2u, _ = io.Copy(upstream, clientBuf)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		u2c, _ = io.Copy(client, upstream)
		if tc, ok := client.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	return c2u + u2c
}
