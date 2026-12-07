package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"
)

func TestProxyAuthorizationToken(t *testing.T) {
	header := "Basic " + base64.StdEncoding.EncodeToString([]byte("sc_egress_abc:"))
	if got := proxyAuthorizationToken(header); got != "sc_egress_abc" {
		t.Fatalf("token = %q", got)
	}
	if got := proxyAuthorizationToken("Bearer nope"); got != "" {
		t.Fatalf("bearer parsed as %q", got)
	}
}

func TestLocalEgressGatewayBuildsCredentialedURLs(t *testing.T) {
	s := &Server{ctx: context.Background()}
	g := newLocalEgressGateway(s, LocalEgressConfig{
		Listen: "127.0.0.1:0", Advertise: "127.0.0.1:8790", DockerNet: "suncrow-runner-net",
	})
	if g == nil {
		t.Fatal("gateway is nil")
	}
	defer func() {
		if g.ln != nil {
			_ = g.ln.Close()
		}
	}()
	if err := g.register(42, "res-1", "sc_egress_token", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	proxyURL, socksURL, netName, err := g.URLs(42)
	if err != nil {
		t.Fatal(err)
	}
	if proxyURL != "http://sc_egress_token@127.0.0.1:8790" ||
		socksURL != "socks5://sc_egress_token@127.0.0.1:8790" ||
		netName != "suncrow-runner-net" {
		t.Fatalf("URLs = %q / %q / %q", proxyURL, socksURL, netName)
	}
}

func TestReadSOCKS5Request(t *testing.T) {
	host := "example.test"
	raw := []byte{0x05, 0x01, 0x00}
	raw = append(raw, 0x03, byte(len(host)))
	raw = append(raw, host...)
	raw = append(raw, 0x01, 0xbb)
	br := bufio.NewReader(strings.NewReader(string(raw)))
	gotHost, gotPort, request, err := readSOCKS5Request(br)
	if err != nil {
		t.Fatal(err)
	}
	if gotHost != host || gotPort != 443 || len(request) != len(raw) {
		t.Fatalf("request = %q:%d bytes=%d", gotHost, gotPort, len(request))
	}
}

func TestLocalProxyAuthResponseIs407(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	go writeLocalProxyAuthRequired(conn)
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "HTTP/1.1 407 ") {
		t.Fatalf("response = %q", line)
	}
}
