package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/yamux"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/link"
)

// serveInboundAgentStreams accepts streams opened by a worker agent. The panel
// never accepts inbound TCP from a task; every byte arrives inside the
// authenticated yamux session.
func (s *Server) serveInboundAgentStreams(
	session *yamux.Session, nodeID string, companyID int64, capacity int,
) {
	if capacity <= 0 {
		capacity = 8
	}
	slots := make(chan struct{}, capacity)
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = stream.Close()
			log.Printf("[egress] worker=%s rejected: stream capacity exhausted", nodeID)
			continue
		}
		go func(stream net.Conn) {
			defer func() {
				<-slots
				_ = stream.Close()
			}()
			_ = stream.SetReadDeadline(time.Now().Add(link.DefaultHandshakeTimeout))
			header, err := link.ReadStreamHeader(stream)
			if err != nil {
				log.Printf("[egress] worker=%s stream header: %v", nodeID, err)
				return
			}
			if header.Kind != link.StreamKindEgress {
				log.Printf("[egress] worker=%s unexpected stream kind %d", nodeID, header.Kind)
				return
			}
			s.serveWorkerEgressStream(stream, header, nodeID, companyID)
		}(stream)
	}
}

func (s *Server) serveWorkerEgressStream(
	stream net.Conn, header link.StreamHeader, workerID string, companyID int64,
) {
	now := time.Now()
	req, err := link.DecodeEgressOpen(header, now)
	if err != nil {
		log.Printf("[egress] worker=%s preamble: %v", workerID, err)
		return
	}
	if req.CompanyID != companyID {
		log.Printf("[egress] worker=%s company %d does not match link company %d", workerID, req.CompanyID, companyID)
		return
	}
	store := s.taskExecutionStore()
	if store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	res, err := store.ValidateEgressToken(ctx, req.EgressToken, workerID)
	cancel()
	if err != nil {
		log.Printf("[egress] worker=%s token rejected: %v", workerID, err)
		return
	}
	if req.CompanyID != res.CompanyID ||
		req.ScopeRevision != res.ScopeRevision ||
		req.TaskID != strconv.FormatInt(res.TaskID, 10) {
		log.Printf("[egress] worker=%s preamble does not match reservation %s", workerID, res.ReservationID)
		return
	}
	deadline := minTime(req.Deadline, res.ExpiresAt, now.Add(5*time.Minute))
	_ = stream.SetDeadline(deadline)
	defer stream.SetDeadline(time.Time{})

	acqCtx, acqCancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = store.AcquireEgressStream(acqCtx, res.ReservationID)
	acqCancel()
	if err != nil {
		log.Printf("[egress] worker=%s reservation=%s acquire: %v", workerID, res.ReservationID, err)
		return
	}
	defer func() {
		relCtx, relCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = store.ReleaseEgressStream(relCtx, res.ReservationID)
		relCancel()
	}()

	runCtx, runCancel := context.WithDeadline(context.Background(), deadline)
	defer runCancel()
	if err := s.serveEgressProtocol(runCtx, stream, res, req.EgressToken, workerID, req.Protocol); err != nil {
		log.Printf("[egress] worker=%s task=%d closed: %v", workerID, res.TaskID, err)
	}
}

func (s *Server) serveEgressProtocol(
	ctx context.Context, client net.Conn, res *db.EgressReservation,
	token, workerID, protocol string,
) error {
	br := bufio.NewReader(client)
	if protocol == "socks5" {
		return s.handlePanelSOCKS5(ctx, client, br, res, token, workerID)
	}
	first, err := br.Peek(1)
	if err != nil {
		return err
	}
	if first[0] == 0x05 {
		return s.handlePanelSOCKS5(ctx, client, br, res, token, workerID)
	}
	req, err := http.ReadRequest(br)
	if err != nil {
		return fmt.Errorf("read proxy request: %w", err)
	}
	if req.Method == http.MethodConnect {
		return s.handlePanelConnect(ctx, client, br, req, res, token, workerID)
	}
	return s.handlePanelPlainHTTP(ctx, client, br, req, res, token, workerID)
}

func (s *Server) handlePanelConnect(
	ctx context.Context, client net.Conn, br *bufio.Reader, req *http.Request,
	res *db.EgressReservation, token, workerID string,
) error {
	defer req.Body.Close()
	authority := strings.TrimSpace(req.Host)
	if authority == "" {
		authority = strings.TrimSpace(req.RequestURI)
	}
	host, port, err := splitEgressAuthority(authority, 443)
	if err != nil {
		_ = writeEgressHTTPError(client, http.StatusBadRequest, "bad CONNECT authority")
		return err
	}
	requestID := uuid.NewString()
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if !db.ProxyScopeAllowsTarget(authorizationScopeEntries(res.Scope), host) {
		s.recordEgressAccess(res, workerID, "proxy.deny", target, "target is outside the frozen scope", "http-connect", requestID, "")
		_ = writeEgressHTTPError(client, http.StatusForbidden, "target is outside the approved task scope")
		return errors.New("target outside task scope")
	}
	tunnel, tbr, resolvedIP, err := s.dialTaskTunnel(ctx, res, token, "http-connect", host, port, requestID)
	if err != nil {
		s.recordEgressAccess(res, workerID, "proxy.deny", target, truncateProbeReason(err.Error()), "http-connect", requestID, "")
		_ = writeEgressHTTPError(client, http.StatusBadGateway, err.Error())
		return err
	}
	defer tunnel.Close()
	s.recordEgressAccess(res, workerID, "proxy.connect", target, "", "http-connect", requestID, resolvedIP)
	if _, err := fmt.Fprintf(client,
		"HTTP/1.1 200 Connection Established\r\n"+
			"Proxy-Agent: Suncrow-EgressConnector\r\n\r\n"); err != nil {
		return err
	}
	relayBuffered(client, br, tunnel, tbr)
	return nil
}

func (s *Server) handlePanelPlainHTTP(
	ctx context.Context, client net.Conn, br *bufio.Reader, first *http.Request,
	res *db.EgressReservation, token, workerID string,
) error {
	var origin string
	req := first
	for {
		if req == nil {
			var err error
			req, err = http.ReadRequest(br)
			if err != nil {
				return err
			}
		}
		closeAfter := req.Close
		wantsUpgrade := requestWantsUpgrade(req)
		if err := validateProxyRequestFraming(req); err != nil {
			_ = writeEgressHTTPError(client, http.StatusBadRequest, err.Error())
			req.Body.Close()
			return err
		}
		host, port, authority, err := absoluteProxyAuthority(req)
		if err != nil {
			_ = writeEgressHTTPError(client, http.StatusBadRequest, err.Error())
			req.Body.Close()
			return err
		}
		if origin == "" {
			origin = strings.ToLower(authority)
		} else if !strings.EqualFold(origin, authority) {
			_ = writeEgressHTTPError(client, http.StatusBadRequest, "proxy connection cannot switch origin")
			req.Body.Close()
			return errors.New("plain HTTP proxy connection changed origin")
		}
		requestID := uuid.NewString()
		target := net.JoinHostPort(host, strconv.Itoa(port))
		if !db.ProxyScopeAllowsTarget(authorizationScopeEntries(res.Scope), host) {
			s.recordEgressAccess(res, workerID, "proxy.deny", target, "target is outside the frozen scope", "http", requestID, "")
			_ = writeEgressHTTPError(client, http.StatusForbidden, "target is outside the approved task scope")
			req.Body.Close()
			return errors.New("target outside task scope")
		}
		tunnel, tbr, resolvedIP, err := s.dialTaskTunnel(ctx, res, token, "http-connect", host, port, requestID)
		if err != nil {
			s.recordEgressAccess(res, workerID, "proxy.deny", target, truncateProbeReason(err.Error()), "http", requestID, "")
			_ = writeEgressHTTPError(client, http.StatusBadGateway, err.Error())
			req.Body.Close()
			return err
		}
		out := req.Clone(ctx)
		out.RequestURI = ""
		out.URL.Scheme = ""
		out.URL.Host = ""
		out.Host = authority
		sanitizeProxyRequest(out)
		if err := out.Write(tunnel); err != nil {
			tunnel.Close()
			req.Body.Close()
			return err
		}
		req.Body.Close()
		resp, err := http.ReadResponse(tbr, out)
		if err != nil {
			tunnel.Close()
			return err
		}
		if resp.StatusCode == http.StatusSwitchingProtocols {
			if !wantsUpgrade {
				resp.Body.Close()
				tunnel.Close()
				_ = writeEgressHTTPError(client, http.StatusBadGateway, "origin switched protocols without a client upgrade request")
				s.recordEgressAccess(res, workerID, "proxy.deny", target, "unexpected 101 response", "http-upgrade", requestID, resolvedIP)
				return errors.New("origin returned 101 without a client upgrade request")
			}
			s.recordEgressAccess(res, workerID, "proxy.connect", target, "", "http-upgrade", requestID, resolvedIP)
			if err := writeResponseHead(client, resp); err != nil {
				resp.Body.Close()
				tunnel.Close()
				return err
			}
			relayBuffered(tunnel, tbr, client, br)
			resp.Body.Close()
			return nil
		}
		s.recordEgressAccess(res, workerID, "proxy.connect", target, "", "http", requestID, resolvedIP)
		if err := resp.Write(client); err != nil {
			resp.Body.Close()
			tunnel.Close()
			return err
		}
		resp.Body.Close()
		tunnel.Close()
		if closeAfter || req.Close || resp.Close {
			return nil
		}
		req = nil
	}
}

func (s *Server) handlePanelSOCKS5(
	ctx context.Context, client net.Conn, br *bufio.Reader,
	res *db.EgressReservation, token, workerID string,
) error {
	host, port, raw, err := readSOCKS5Connect(br)
	if err != nil {
		return err
	}
	requestID := uuid.NewString()
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if !db.ProxyScopeAllowsTarget(authorizationScopeEntries(res.Scope), host) {
		s.recordEgressAccess(res, workerID, "proxy.deny", target, "target is outside the frozen scope", "socks5", requestID, "")
		writeSOCKS5Failure(client, 0x02)
		return errors.New("target outside task scope")
	}
	tunnel, err := s.openTaskTunnel(res, token, "socks5", host, port, requestID)
	if err != nil {
		s.recordEgressAccess(res, workerID, "proxy.deny", target, truncateProbeReason(err.Error()), "socks5", requestID, "")
		writeSOCKS5Failure(client, 0x01)
		return err
	}
	defer tunnel.Close()
	if _, err := tunnel.Write(raw); err != nil {
		return err
	}
	tbr := bufio.NewReader(tunnel)
	resolvedIP, rep, err := relaySOCKS5Handshake(tunnel, tbr, client)
	if err != nil {
		s.recordEgressAccess(res, workerID, "proxy.deny", target, truncateProbeReason(err.Error()), "socks5", requestID, "")
		return err
	}
	s.recordEgressAccess(res, workerID, "proxy.connect", target, "", "socks5", requestID, resolvedIP)
	_ = rep
	relayBuffered(client, br, tunnel, tbr)
	return nil
}

func (s *Server) openTaskTunnel(
	res *db.EgressReservation, token, scheme, host string, port int, requestID string,
) (net.Conn, error) {
	if s.agentLinkFor(res.TunnelID) == nil {
		return nil, link.ErrProxyLinkOffline
	}
	deadline := taskTunnelDeadline(time.Now(), res.ExpiresAt)
	req := link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeTaskEgress,
		TaskID: strconv.FormatInt(res.TaskID, 10), EgressToken: token,
		ScopeRevision: res.ScopeRevision, CompanyID: res.CompanyID,
		Scheme: scheme, Host: host, Port: port,
		ScopeDomains: res.Scope.Domains, ScopeCIDRs: res.Scope.CIDRs,
		Deadline: deadline, RequestID: requestID,
	}
	if err := req.ValidateTaskProxy(time.Now()); err != nil {
		return nil, err
	}
	stream, err := s.openAgentProxyStream(res.TunnelID, req)
	if err != nil {
		return nil, err
	}
	_ = stream.SetDeadline(deadline)
	return stream, nil
}

// taskTunnelMaxLifetime is the agent-side ceiling for a task proxy request.
// The agent rejects deadlines that land more than five minutes after its own
// clock. A deadline set exactly at the ceiling is racy: a few milliseconds of
// clock skew or transit delay is enough to trip the check, so the panel keeps
// a safety margin inside the window it is allowed to grant.
const (
	taskTunnelMaxLifetime    = 5 * time.Minute
	taskTunnelClockSkewGuard = 30 * time.Second
)

func taskTunnelDeadline(now, expiresAt time.Time) time.Time {
	return minTime(expiresAt, now.Add(taskTunnelMaxLifetime-taskTunnelClockSkewGuard))
}

// dialTaskTunnel opens a task proxy stream and completes an HTTP CONNECT to the
// target. The returned reader may already hold bytes past the response head.
func (s *Server) dialTaskTunnel(
	ctx context.Context, res *db.EgressReservation, token, scheme, host string,
	port int, requestID string,
) (net.Conn, *bufio.Reader, string, error) {
	tunnel, err := s.openTaskTunnel(res, token, scheme, host, port, requestID)
	if err != nil {
		return nil, nil, "", err
	}
	authority := net.JoinHostPort(host, strconv.Itoa(port))
	if _, err := fmt.Fprintf(tunnel,
		"CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n",
		authority, authority); err != nil {
		tunnel.Close()
		return nil, nil, "", err
	}
	tbr := bufio.NewReader(tunnel)
	resp, err := http.ReadResponse(tbr, &http.Request{Method: http.MethodConnect})
	if err != nil {
		tunnel.Close()
		return nil, nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		tunnel.Close()
		return nil, nil, "", fmt.Errorf("tunnel returned %s: %s", resp.Status, strings.TrimSpace(string(message)))
	}
	resolved := strings.TrimSpace(resp.Header.Get("X-Suncrow-Resolved-IP"))
	select {
	case <-ctx.Done():
		tunnel.Close()
		return nil, nil, "", ctx.Err()
	default:
	}
	return tunnel, tbr, resolved, nil
}

func (s *Server) recordEgressAccess(
	res *db.EgressReservation, workerID, action, target, reason, protocol, requestID, resolvedIP string,
) {
	store := s.proxyNodeStore()
	if store == nil || res == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	event := db.ProxyAccessEvent{
		CompanyID: res.CompanyID, RunnerID: res.TunnelID, TaskID: res.TaskID,
		Target: target, Action: action, Reason: reason, RequestID: requestID,
		RequestedBy: "worker:" + workerID, Protocol: protocol,
		Purpose: link.ProxyPurposeTaskEgress, ScopeRevision: res.ScopeRevision,
		ResolvedIP: resolvedIP,
	}
	if err := store.RecordProxyAccess(ctx, event); err != nil {
		log.Printf("[egress] audit task=%d action=%s: %v", res.TaskID, action, err)
	}
}

func authorizationScopeEntries(scope db.AuthorizationScope) []db.ProxyScopeEntry {
	out := make([]db.ProxyScopeEntry, 0, len(scope.Domains)+len(scope.CIDRs))
	for _, domain := range scope.Domains {
		out = append(out, db.ProxyScopeEntry{Kind: "domain", Value: domain})
	}
	for _, cidr := range scope.CIDRs {
		out = append(out, db.ProxyScopeEntry{Kind: "cidr", Value: cidr})
	}
	return out
}

func splitEgressAuthority(raw string, defaultPort int) (string, int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0, errors.New("authority is required")
	}
	if strings.Contains(raw, ":") {
		host, portText, err := net.SplitHostPort(raw)
		if err == nil {
			port, err := strconv.Atoi(portText)
			if err != nil || port <= 0 || port > 65535 {
				return "", 0, errors.New("invalid port")
			}
			return strings.Trim(host, "[]"), port, nil
		}
		if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
			if addr, aerr := netip.ParseAddr(strings.Trim(raw, "[]")); aerr == nil {
				return addr.String(), defaultPort, nil
			}
			return "", 0, errors.New("invalid authority; use host:port")
		}
		if addr, aerr := netip.ParseAddr(raw); aerr == nil {
			return addr.String(), defaultPort, nil
		}
		return "", 0, errors.New("invalid authority; use host:port")
	}
	return strings.Trim(raw, "[]"), defaultPort, nil
}

func absoluteProxyAuthority(req *http.Request) (host string, port int, authority string, err error) {
	if req.URL == nil || req.URL.Host == "" {
		return "", 0, "", errors.New("absolute-form URL required for an HTTP proxy")
	}
	defaultPort := 80
	if strings.EqualFold(req.URL.Scheme, "https") {
		defaultPort = 443
	}
	host, port, err = splitEgressAuthority(req.URL.Host, defaultPort)
	if err != nil {
		return "", 0, "", err
	}
	authority = net.JoinHostPort(host, strconv.Itoa(port))
	if req.Host != "" {
		h, p, herr := splitEgressAuthority(req.Host, defaultPort)
		if herr != nil || !strings.EqualFold(h, host) || p != port {
			return "", 0, "", errors.New("Host header does not match the absolute-form authority")
		}
	}
	if req.Method == http.MethodConnect {
		return "", 0, "", errors.New("CONNECT is handled on the tunnel path")
	}
	return host, port, authority, nil
}

func sanitizeProxyRequest(req *http.Request) {
	for _, header := range []string{
		"Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate",
		"Keep-Alive", "TE", "Trailer",
	} {
		req.Header.Del(header)
	}
	upgrade := false
	if connection := req.Header.Get("Connection"); connection != "" {
		for _, token := range strings.Split(connection, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			if strings.EqualFold(token, "upgrade") {
				upgrade = true
				continue
			}
			req.Header.Del(token)
		}
	}
	if !upgrade {
		req.Header.Del("Connection")
		req.Header.Del("Upgrade")
	}
}

func requestWantsUpgrade(req *http.Request) bool {
	if req == nil {
		return false
	}
	return headerHasToken(req.Header.Get("Connection"), "upgrade") &&
		strings.TrimSpace(req.Header.Get("Upgrade")) != ""
}

func validateProxyRequestFraming(req *http.Request) error {
	if req == nil {
		return errors.New("request is required")
	}
	if len(req.Header.Values("Content-Length")) > 1 {
		return errors.New("multiple Content-Length headers are not allowed")
	}
	if len(req.TransferEncoding) > 0 && len(req.Header.Values("Content-Length")) > 0 {
		return errors.New("Content-Length and Transfer-Encoding cannot be combined")
	}
	return nil
}

func writeResponseHead(w io.Writer, resp *http.Response) error {
	if _, err := fmt.Fprintf(w, "HTTP/1.1 %s\r\n", resp.Status); err != nil {
		return err
	}
	if err := resp.Header.Write(w); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\r\n")
	return err
}

func writeEgressHTTPError(w io.Writer, status int, message string) error {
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
			"Proxy-Agent: Suncrow-EgressConnector\r\n\r\n%s",
		status, http.StatusText(status), len(body), body)
	return err
}

// readSOCKS5Connect parses a no-auth SOCKS5 greeting and CONNECT request while
// preserving the exact bytes so the tunnel can consume the same handshake.
func readSOCKS5Connect(br *bufio.Reader) (string, int, []byte, error) {
	var raw bytes.Buffer
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil {
		return "", 0, nil, err
	}
	raw.Write(head)
	if head[0] != 0x05 {
		return "", 0, nil, errors.New("invalid SOCKS5 version")
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return "", 0, nil, err
	}
	raw.Write(methods)
	header := make([]byte, 4)
	if _, err := io.ReadFull(br, header); err != nil {
		return "", 0, nil, err
	}
	raw.Write(header)
	if header[0] != 0x05 || header[1] != 0x01 {
		return "", 0, nil, errors.New("only SOCKS5 CONNECT is supported")
	}
	var host string
	switch header[3] {
	case 0x01:
		addr := make([]byte, 4)
		if _, err := io.ReadFull(br, addr); err != nil {
			return "", 0, nil, err
		}
		raw.Write(addr)
		ip, _ := netip.AddrFromSlice(addr)
		host = ip.String()
	case 0x03:
		length, err := br.ReadByte()
		if err != nil {
			return "", 0, nil, err
		}
		raw.WriteByte(length)
		name := make([]byte, int(length))
		if _, err := io.ReadFull(br, name); err != nil {
			return "", 0, nil, err
		}
		raw.Write(name)
		host = string(name)
	case 0x04:
		addr := make([]byte, 16)
		if _, err := io.ReadFull(br, addr); err != nil {
			return "", 0, nil, err
		}
		raw.Write(addr)
		ip, _ := netip.AddrFromSlice(addr)
		host = ip.String()
	default:
		return "", 0, nil, errors.New("unsupported SOCKS5 address type")
	}
	portRaw := make([]byte, 2)
	if _, err := io.ReadFull(br, portRaw); err != nil {
		return "", 0, nil, err
	}
	raw.Write(portRaw)
	port := int(binary.BigEndian.Uint16(portRaw))
	if port <= 0 {
		return "", 0, nil, errors.New("invalid SOCKS5 port")
	}
	return host, port, raw.Bytes(), nil
}

// relaySOCKS5Handshake forwards the method selection and CONNECT reply from the
// tunnel to the task. It returns the pinned address on success.
func relaySOCKS5Handshake(tunnel net.Conn, tbr *bufio.Reader, client net.Conn) (string, byte, error) {
	return relaySOCKS5HandshakeMode(tunnel, tbr, client, true)
}

// relaySOCKS5HandshakeMode optionally suppresses the method-selection reply.
// The panel-local front door already completed RFC 1929 authentication with the
// client, so it must not send the tunnel's second method-selection frame.
func relaySOCKS5HandshakeMode(
	tunnel net.Conn, tbr *bufio.Reader, client net.Conn, forwardMethod bool,
) (string, byte, error) {
	method := make([]byte, 2)
	if _, err := io.ReadFull(tbr, method); err != nil {
		return "", 0, err
	}
	if forwardMethod {
		if _, err := client.Write(method); err != nil {
			return "", 0, err
		}
	}
	if method[0] != 0x05 || method[1] != 0x00 {
		return "", 0, errors.New("SOCKS5 method negotiation failed")
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(tbr, head); err != nil {
		return "", 0, err
	}
	if _, err := client.Write(head); err != nil {
		return "", 0, err
	}
	if head[0] != 0x05 {
		return "", 0, errors.New("invalid SOCKS5 reply version")
	}
	var addrLen int
	switch head[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		length, err := tbr.ReadByte()
		if err != nil {
			return "", 0, err
		}
		if _, err := client.Write([]byte{length}); err != nil {
			return "", 0, err
		}
		addrLen = int(length)
	default:
		return "", 0, errors.New("unsupported SOCKS5 reply address type")
	}
	addr := make([]byte, addrLen+2)
	if _, err := io.ReadFull(tbr, addr); err != nil {
		return "", 0, err
	}
	if _, err := client.Write(addr); err != nil {
		return "", 0, err
	}
	if head[1] != 0x00 {
		return "", head[1], fmt.Errorf("SOCKS5 CONNECT failed with reply code %d", head[1])
	}
	var resolved string
	if head[3] == 0x01 && addrLen == 4 {
		ip, _ := netip.AddrFromSlice(addr[:4])
		resolved = ip.Unmap().String()
	} else if head[3] == 0x04 && addrLen == 16 {
		ip, _ := netip.AddrFromSlice(addr[:16])
		resolved = ip.Unmap().String()
	}
	return resolved, head[1], nil
}

func socks5FailureReply(code byte) []byte {
	return []byte{0x05, code, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
}

func writeSOCKS5Failure(client net.Conn, code byte) {
	_, _ = client.Write([]byte{0x05, 0x00})
	_, _ = client.Write(socks5FailureReply(code))
}

func relayBuffered(a net.Conn, aReader *bufio.Reader, b net.Conn, bReader *bufio.Reader) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(b, aReader)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(a, bReader)
		done <- struct{}{}
	}()
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

func minTime(values ...time.Time) time.Time {
	var out time.Time
	for _, value := range values {
		if value.IsZero() {
			continue
		}
		if out.IsZero() || value.Before(out) {
			out = value
		}
	}
	return out
}
