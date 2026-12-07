package sandbox

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func streamPolicy(t *testing.T, cidrs ...string) *EgressPolicy {
	t.Helper()
	policy, err := NewEgressPolicy("stream-test", nil, cidrs, nil)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func TestServeHTTPConnectStreamRejectsPreambleMismatch(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		_, err := ServeHTTPConnectStream(
			context.Background(), server, nil, streamPolicy(t, "10.0.0.1/32"),
			"test", "10.0.0.1", 443,
		)
		errCh <- err
	}()

	if _, err := io.WriteString(client, "CONNECT 10.0.0.2:443 HTTP/1.1\r\nHost: 10.0.0.2:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if err := <-errCh; err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("ServeHTTPConnectStream = %v, want target mismatch", err)
	}
}

func TestServeHTTPConnectStreamDeniesOutOfScope(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		_, err := ServeHTTPConnectStream(
			context.Background(), server, nil, streamPolicy(t, "10.0.0.2/32"),
			"test", "10.0.0.1", 443,
		)
		errCh <- err
	}()

	if _, err := io.WriteString(client, "CONNECT 10.0.0.1:443 HTTP/1.1\r\nHost: 10.0.0.1:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if err := <-errCh; err == nil || !strings.Contains(err.Error(), "egress denied") {
		t.Fatalf("ServeHTTPConnectStream = %v, want egress denial", err)
	}
}

func TestServeHTTPConnectStreamReportsPinnedIP(t *testing.T) {
	client, server := net.Pipe()
	upstream, upstreamPeer := net.Pipe()
	defer client.Close()
	defer server.Close()
	defer upstreamPeer.Close()

	policy := streamPolicy(t, "10.0.0.1/32")
	policy.Dialer = func(context.Context, string, string) (net.Conn, error) {
		return upstream, nil
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := ServeHTTPConnectStream(
			context.Background(), server, nil, policy, "test", "10.0.0.1", 443,
		)
		errCh <- err
	}()

	if _, err := io.WriteString(client, "CONNECT 10.0.0.1:443 HTTP/1.1\r\nHost: 10.0.0.1:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Suncrow-Resolved-IP"); got != "10.0.0.1" {
		t.Fatalf("resolved IP header = %q, want 10.0.0.1", got)
	}
	_ = upstreamPeer.Close()
	_ = client.Close()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeHTTPConnectStream = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ServeHTTPConnectStream did not return")
	}
}

func TestServeSOCKS5StreamReportsPinnedIP(t *testing.T) {
	client, server := net.Pipe()
	upstream, upstreamPeer := net.Pipe()
	defer client.Close()
	defer server.Close()
	defer upstreamPeer.Close()

	policy := streamPolicy(t, "10.0.0.1/32")
	policy.Dialer = func(context.Context, string, string) (net.Conn, error) {
		return upstream, nil
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := ServeSOCKS5Stream(
			context.Background(), server, nil, policy, "test", "10.0.0.1", 443,
		)
		errCh <- err
	}()

	if _, err := client.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var method [2]byte
	if _, err := io.ReadFull(client, method[:]); err != nil {
		t.Fatal(err)
	}
	if method != [2]byte{0x05, 0x00} {
		t.Fatalf("method reply = %v", method)
	}
	req := []byte{0x05, 0x01, 0x00, 0x01, 10, 0, 0, 1, 0x01, 0xbb}
	if _, err := client.Write(req); err != nil {
		t.Fatal(err)
	}
	var reply [4]byte
	if _, err := io.ReadFull(client, reply[:]); err != nil {
		t.Fatal(err)
	}
	if reply != [4]byte{0x05, 0x00, 0x00, 0x01} {
		t.Fatalf("reply = %v, want success/IPv4", reply)
	}
	var bound [6]byte
	if _, err := io.ReadFull(client, bound[:]); err != nil {
		t.Fatal(err)
	}
	if got := netip.AddrFrom4([4]byte{bound[0], bound[1], bound[2], bound[3]}); got.String() != "10.0.0.1" {
		t.Fatalf("bound IP = %s, want 10.0.0.1", got)
	}
	_ = upstreamPeer.Close()
	_ = client.Close()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeSOCKS5Stream = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ServeSOCKS5Stream did not return")
	}
}

func TestServeSOCKS5StreamRejectsPreambleMismatch(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		_, err := ServeSOCKS5Stream(
			context.Background(), server, nil, streamPolicy(t, "10.0.0.2/32"),
			"test", "10.0.0.1", 443,
		)
		errCh <- err
	}()
	if _, err := client.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var method [2]byte
	if _, err := io.ReadFull(client, method[:]); err != nil {
		t.Fatal(err)
	}
	req := []byte{0x05, 0x01, 0x00, 0x01, 10, 0, 0, 2, 0x01, 0xbb}
	if _, err := client.Write(req); err != nil {
		t.Fatal(err)
	}
	var reply [4]byte
	if _, err := io.ReadFull(client, reply[:]); err != nil {
		t.Fatal(err)
	}
	if reply[1] != 0x02 {
		t.Fatalf("reply code = %d, want 0x02", reply[1])
	}
	var ignored [6]byte
	if _, err := io.ReadFull(client, ignored[:]); err != nil {
		t.Fatal(err)
	}
	if err := <-errCh; err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("ServeSOCKS5Stream = %v, want target mismatch", err)
	}
}

func TestProbeHTTPConnectStreamClosesUpstreamAfterHandshake(t *testing.T) {
	client, server := net.Pipe()
	upstream, upstreamPeer := net.Pipe()
	defer client.Close()
	defer server.Close()
	defer upstreamPeer.Close()

	policy := streamPolicy(t, "10.0.0.1/32")
	policy.Dialer = func(context.Context, string, string) (net.Conn, error) {
		return upstream, nil
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := ProbeHTTPConnectStream(
			context.Background(), server, nil, policy, "probe", "10.0.0.1", 443,
		)
		errCh <- err
	}()
	if _, err := io.WriteString(client, "CONNECT 10.0.0.1:443 HTTP/1.1\r\nHost: 10.0.0.1:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("ProbeHTTPConnectStream = %v", err)
	}
	var buf [1]byte
	if _, err := upstreamPeer.Read(buf[:]); err == nil {
		t.Fatal("upstream remained open after the probe handshake")
	}
}

func TestProbeSOCKS5StreamClosesUpstreamAfterHandshake(t *testing.T) {
	client, server := net.Pipe()
	upstream, upstreamPeer := net.Pipe()
	defer client.Close()
	defer server.Close()
	defer upstreamPeer.Close()

	policy := streamPolicy(t, "10.0.0.1/32")
	policy.Dialer = func(context.Context, string, string) (net.Conn, error) {
		return upstream, nil
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := ProbeSOCKS5Stream(
			context.Background(), server, nil, policy, "probe", "10.0.0.1", 443,
		)
		errCh <- err
	}()
	if _, err := client.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var method [2]byte
	if _, err := io.ReadFull(client, method[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte{0x05, 0x01, 0x00, 0x01, 10, 0, 0, 1, 0x01, 0xbb}); err != nil {
		t.Fatal(err)
	}
	var reply [10]byte
	if _, err := io.ReadFull(client, reply[:]); err != nil {
		t.Fatal(err)
	}
	if reply[1] != 0x00 {
		t.Fatalf("reply code = %d, want success", reply[1])
	}
	if err := <-errCh; err != nil {
		t.Fatalf("ProbeSOCKS5Stream = %v", err)
	}
	var buf [1]byte
	if _, err := upstreamPeer.Read(buf[:]); err == nil {
		t.Fatal("upstream remained open after the probe handshake")
	}
}

func TestSOCKS5SuccessReplyIPv6(t *testing.T) {
	reply := socks5SuccessReply(netip.MustParseAddr("fd00::1"))
	if len(reply) != 22 || reply[3] != 0x04 {
		t.Fatalf("reply = %v, want IPv6 success", reply)
	}
}
