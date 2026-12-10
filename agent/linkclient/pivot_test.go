package linkclient

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

func testPivotToken(seed byte) []byte {
	return bytes.Repeat([]byte{seed}, 32)
}

func startEchoServer(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	host, portRaw, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func startTestPivot(
	t *testing.T, nodeID string, token []byte, scopeCIDRs []string,
	next *pivotClient, ttl time.Duration,
) *pivotServer {
	t.Helper()
	if ttl == 0 {
		ttl = time.Hour
	}
	srv, err := startPivot(
		context.Background(),
		PivotOptions{
			Listen:         "127.0.0.1:0",
			Token:          token,
			CIDRs:          scopeCIDRs,
			TTL:            ttl,
			MaxConns:       8,
			AllowedSources: []string{"127.0.0.1/32"},
		},
		1,
		nodeID,
		t.TempDir(),
		next,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func testPivotClient(t *testing.T, srv *pivotServer, token []byte) *pivotClient {
	t.Helper()
	client, err := newPivotClient(&PivotNext{
		Endpoint: srv.ln.Addr().String(), Token: token, Fingerprint: srv.fingerprint,
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestPivotRelaysToScopedTarget(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client := testPivotClient(t, srv, token)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resolved, err := client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if resolved.String() != host {
		t.Fatalf("resolved = %s, want %s", resolved, host)
	}
	if _, err := conn.Write([]byte("hello-pivot")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("hello-pivot"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello-pivot" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestPivotRejectsWrongToken(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client := testPivotClient(t, srv, testPivotToken('b'))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("Dial = %v, want authentication failure", err)
	}
}

func TestPivotRejectsWrongFingerprint(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client, err := newPivotClient(&PivotNext{
		Endpoint:    srv.ln.Addr().String(),
		Token:       token,
		Fingerprint: "sha256:" + strings.Repeat("0", 64),
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("Dial = %v, want a fingerprint mismatch", err)
	}
}

func TestPivotRefusesPublicBindWithoutOverride(t *testing.T) {
	if _, _, err := normalizePivotListen("0.0.0.0:9443", false); err == nil {
		t.Fatal("normalizePivotListen accepted an all-interface bind without --pivot-allow-public")
	}
	if _, _, err := normalizePivotListen("8.8.8.8:9443", false); err == nil {
		t.Fatal("normalizePivotListen accepted a public bind without --pivot-allow-public")
	}
}

func TestPivotRejectsOutOfScopeTarget(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"10.0.0.0/8"}, nil, 0)
	client := testPivotClient(t, srv, token)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), pivotErrScope) {
		t.Fatalf("Dial = %v, want %s", err, pivotErrScope)
	}
}

func TestPivotRejectsChainLoop(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client := testPivotClient(t, srv, token)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := client.Dial(ctx, []string{"entry", "edge"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), pivotErrChainLoop) {
		t.Fatalf("Dial = %v, want %s", err, pivotErrChainLoop)
	}
}

func TestPivotRejectsForeignCompany(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client, err := newPivotClient(&PivotNext{
		Endpoint: srv.ln.Addr().String(), Token: token, Fingerprint: srv.fingerprint,
	}, 2)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), pivotErrCompany) {
		t.Fatalf("Dial = %v, want %s", err, pivotErrCompany)
	}
}

func TestPivotRejectsExpiredListener(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 50*time.Millisecond)
	client := testPivotClient(t, srv, token)
	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil || !strings.Contains(err.Error(), pivotErrExpired) {
		t.Fatalf("Dial = %v, want %s", err, pivotErrExpired)
	}
}

func TestPivotRejectsDisallowedSource(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv, err := startPivot(
		context.Background(),
		PivotOptions{
			Listen:         "127.0.0.1:0",
			Token:          token,
			CIDRs:          []string{"127.0.0.1/32"},
			TTL:            time.Hour,
			MaxConns:       8,
			AllowedSources: []string{"10.0.0.0/8"},
		},
		1, "edge", t.TempDir(), nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	client := testPivotClient(t, srv, token)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err == nil {
		t.Fatal("Dial succeeded from a source outside the pivot allowlist")
	}
}

func TestPivotCloseDoesNotHangOnIdleTarget(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		close(accepted)
		_, _ = io.Copy(io.Discard, conn)
		_ = conn.Close()
	}()
	host, portRaw, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil {
		t.Fatal(err)
	}

	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	client := testPivotClient(t, srv, token)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := client.Dial(ctx, []string{"entry"}, "task-1", "req-1", host, port, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("target connection was not established")
	}

	done := make(chan struct{})
	go func() {
		srv.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pivot server Close hung on an idle target")
	}
}

func TestPivotChainRoutesThroughEveryHop(t *testing.T) {
	host, port := startEchoServer(t)
	finalToken := testPivotToken('d')
	final := startTestPivot(t, "D", finalToken, []string{"127.0.0.1/32"}, nil, 0)
	cToken := testPivotToken('c')
	cNext := testPivotClient(t, final, finalToken)
	middle := startTestPivot(t, "C", cToken, []string{"127.0.0.1/32"}, cNext, 0)
	bToken := testPivotToken('b')
	bNext := testPivotClient(t, middle, cToken)
	entry := startTestPivot(t, "B", bToken, []string{"127.0.0.1/32"}, bNext, 0)
	client := testPivotClient(t, entry, bToken)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resolved, err := client.Dial(ctx, []string{"panel-entry"}, "task-42", "req-42", host, port, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if resolved.String() != host {
		t.Fatalf("resolved = %s, want %s", resolved, host)
	}
	if _, err := conn.Write([]byte("three-hop")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("three-hop"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "three-hop" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestProxyStreamProbeUsesPivotChain(t *testing.T) {
	host, port := startEchoServer(t)
	token := testPivotToken('a')
	srv := startTestPivot(t, "edge", token, []string{"127.0.0.1/32"}, nil, 0)
	pivotNext := testPivotClient(t, srv, token)

	client, server := net.Pipe()
	defer client.Close()
	req := link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeReachability, CompanyID: 1,
		Scheme: "http-connect", Host: host, Port: port,
		ScopeCIDRs: []string{"127.0.0.1/32"},
		Deadline:   time.Now().Add(5 * time.Second), RequestID: "probe-pivot",
	}
	done := make(chan error, 1)
	go func() {
		done <- serveProxyStream(
			context.Background(), server,
			&Identity{CompanyID: 1, RunnerID: "entry", ExecutionMode: "tunnel"},
			newReservationRegistry(), newActiveProxyRegistry(), pivotNext, true,
		)
	}()
	if err := link.WriteStreamHeader(client, link.StreamKindProxy, req); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(
		client, "CONNECT %s:%d HTTP/1.1\r\nHost: %s:%d\r\n\r\n",
		host, port, host, port,
	); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(client)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %d, want 200 (body=%s)", resp.StatusCode, body)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveProxyStream = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serveProxyStream did not finish")
	}
}
