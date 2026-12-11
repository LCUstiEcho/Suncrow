package sandbox

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestUpstreamRelayForwardsOnlyAllowedSource(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	relay, err := NewUpstreamRelay(upstream.Addr().String(), []string{"127.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer ln.Close()
	go func() { _ = relay.serve(ctx, ln) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestUpstreamRelayWritesBridgeCredentialPrelude(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	lines := make(chan string, 1)
	go func() {
		conn, err := upstream.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, len(EncodeBridgeAuth("sc_egress_test")))
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		lines <- string(buf)
		_, _ = io.Copy(conn, conn)
	}()

	relay, err := NewUpstreamRelay(upstream.Addr().String(), []string{"127.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	relay.Token = "sc_egress_test"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer ln.Close()
	go func() { _ = relay.serve(ctx, ln) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	select {
	case got := <-lines:
		if got != string(EncodeBridgeAuth("sc_egress_test")) {
			t.Fatalf("prelude = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not write the bridge credential prelude")
	}
}

func TestUpstreamRelayRejectsDeniedSource(t *testing.T) {
	relay, err := NewUpstreamRelay("127.0.0.1:9", []string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	if relay.allowedRemote(&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 1234}) {
		t.Fatal("loopback source was allowed by a 10/8-only relay")
	}
}

func TestNewUpstreamRelayRequiresAllowedSource(t *testing.T) {
	if _, err := NewUpstreamRelay("127.0.0.1:3128", nil); err == nil ||
		!strings.Contains(err.Error(), "allowed source") {
		t.Fatalf("NewUpstreamRelay without sources = %v", err)
	}
}
