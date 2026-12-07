package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
)

func TestProbeHTTPConnect(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		br := bufio.NewReader(server)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		if req.Method != http.MethodConnect || req.RequestURI != "10.0.0.1:443" {
			_, _ = io.WriteString(server, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
			return
		}
		_, _ = io.WriteString(server,
			"HTTP/1.1 200 Connection Established\r\n"+
				"X-Suncrow-Resolved-IP: 10.0.0.1\r\n\r\n")
	}()
	ip, err := probeHTTPConnect(client, "10.0.0.1", 443)
	if err != nil {
		t.Fatal(err)
	}
	if ip != "10.0.0.1" {
		t.Fatalf("resolved IP = %q, want 10.0.0.1", ip)
	}
}

func TestProbeSOCKS5(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		greeting := make([]byte, 3)
		if _, err := io.ReadFull(server, greeting); err != nil {
			return
		}
		_, _ = server.Write([]byte{0x05, 0x00})
		header := make([]byte, 4)
		if _, err := io.ReadFull(server, header); err != nil {
			return
		}
		if header[1] != 0x01 || header[3] != 0x01 {
			return
		}
		rest := make([]byte, 6)
		if _, err := io.ReadFull(server, rest); err != nil {
			return
		}
		_, _ = server.Write([]byte{0x05, 0x00, 0x00, 0x01, 10, 0, 0, 1, 0, 0})
	}()
	ip, err := probeSOCKS5(client, "10.0.0.1", 443)
	if err != nil {
		t.Fatal(err)
	}
	if ip != "10.0.0.1" {
		t.Fatalf("resolved IP = %q, want 10.0.0.1", ip)
	}
}

func TestProbeHTTPConnectReportsTunnelError(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
			return
		}
		_, _ = fmt.Fprint(server,
			"HTTP/1.1 403 Forbidden\r\nContent-Length: 13\r\nConnection: close\r\n\r\negress denied")
	}()
	if _, err := probeHTTPConnect(client, "10.0.0.1", 443); err == nil {
		t.Fatal("probeHTTPConnect succeeded on a 403 response")
	}
}

func TestNormalizeProbeTarget(t *testing.T) {
	cases := map[string]string{
		" 10.0.0.1 ":   "10.0.0.1",
		"[fd00::1]":    "fd00::1",
		"[not-an-ip]":  "[not-an-ip]",
		"dc1.corp.com": "dc1.corp.com",
	}
	for input, want := range cases {
		if got := normalizeProbeTarget(input); got != want {
			t.Errorf("normalizeProbeTarget(%q) = %q, want %q", input, got, want)
		}
	}
}
