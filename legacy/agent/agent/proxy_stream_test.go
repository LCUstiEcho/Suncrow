package agent

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow-legacy-agent/link"
)

func startEcho(t *testing.T) (string, int) {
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
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func TestServeProxyStreamRelaysReservedTaskEgress(t *testing.T) {
	targetHost, targetPort := startEcho(t)
	token := "sc_egress_test_token_1234567890"
	identity := &Identity{RunnerID: "agent-1", CompanyID: 7, ExecutionMode: "tunnel"}

	registry := newReservationRegistry()
	res, err := newTunnelReservation(link.EgressPrepare{
		Type:          link.ControlEgressPrepare,
		ReservationID: "res-1",
		TaskID:        "1",
		CompanyID:     7,
		ScopeRevision: 1,
		TokenHash:     link.TokenHash(token),
		ScopeCIDRs:    []string{"127.0.0.1/32"},
		ExpiresAt:     time.Now().Add(time.Minute),
		MaxStreams:    4,
	}, identity, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry.tunnels[res.ID] = res

	client, server := net.Pipe()
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		done <- serveProxyStream(
			context.Background(), server, identity, registry, newActiveProxyRegistry(),
		)
	}()
	t.Cleanup(func() { _ = client.Close() })

	req := link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeTaskEgress, TaskID: "1",
		EgressToken: token, ScopeRevision: 1, CompanyID: 7,
		Scheme: "http-connect", Host: targetHost, Port: targetPort,
		ScopeCIDRs: []string{"127.0.0.1/32"},
		Deadline:   time.Now().Add(10 * time.Second), RequestID: "req-1",
	}
	if err := link.WriteStreamHeader(client, link.StreamKindProxy, req); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(client,
		"CONNECT "+net.JoinHostPort(targetHost, strconv.Itoa(targetPort))+" HTTP/1.1\r\n"+
			"Host: "+net.JoinHostPort(targetHost, strconv.Itoa(targetPort))+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(client)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Suncrow-Resolved-IP"); got != "127.0.0.1" {
		t.Fatalf("resolved IP = %q", got)
	}
	if _, err := io.WriteString(client, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo = %q", buf)
	}
	_ = client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveProxyStream: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveProxyStream did not finish")
	}
}

func TestServeProxyStreamRejectsWithoutReservation(t *testing.T) {
	identity := &Identity{RunnerID: "agent-1", CompanyID: 7, ExecutionMode: "tunnel"}
	client, server := net.Pipe()
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		done <- serveProxyStream(
			context.Background(), server, identity, newReservationRegistry(), newActiveProxyRegistry(),
		)
	}()
	defer client.Close()

	req := link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeTaskEgress, TaskID: "1",
		EgressToken: "sc_egress_missing", ScopeRevision: 1, CompanyID: 7,
		Scheme: "http-connect", Host: "127.0.0.1", Port: 9,
		Deadline: time.Now().Add(10 * time.Second), RequestID: "req-2",
	}
	if err := link.WriteStreamHeader(client, link.StreamKindProxy, req); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected rejection")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveProxyStream did not reject")
	}
}
