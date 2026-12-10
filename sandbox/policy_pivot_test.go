package sandbox

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func pivotPolicy(t *testing.T) *EgressPolicy {
	t.Helper()
	p, err := NewEgressPolicy(
		"pivot-test",
		[]string{"allowed.example"},
		[]string{"10.10.0.0/16"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAllowsHostChecksScopeWithoutDNS(t *testing.T) {
	p := pivotPolicy(t)
	cases := []struct {
		host string
		want bool
	}{
		{"allowed.example", true},
		{"a.allowed.example", true},
		{"notallowed.example", false},
		{"10.10.1.5", true},
		{"10.20.1.5", false},
		{"[10.10.1.5]", true},
		{"", false},
	}
	for _, tc := range cases {
		if got := p.AllowsHost(tc.host); got != tc.want {
			t.Errorf("AllowsHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestDialPinnedViaPivotReturnsDownstreamAddress(t *testing.T) {
	p := pivotPolicy(t)
	var gotHost, gotProtocol string
	var gotPort int
	p.DialVia = func(_ context.Context, host string, port int, protocol string) (net.Conn, netip.Addr, error) {
		gotHost, gotPort, gotProtocol = host, port, protocol
		client, server := net.Pipe()
		_ = server.Close()
		return client, netip.MustParseAddr("10.10.7.8"), nil
	}
	conn, resolved, err := p.DialPinned(context.Background(), "a.allowed.example", 443, "socks5")
	if err != nil {
		t.Fatalf("DialPinned = %v", err)
	}
	_ = conn.Close()
	if gotHost != "a.allowed.example" || gotPort != 443 || gotProtocol != "socks5" {
		t.Fatalf("DialVia got %q:%d %q", gotHost, gotPort, gotProtocol)
	}
	if resolved.String() != "10.10.7.8" {
		t.Fatalf("resolved = %s, want 10.10.7.8", resolved)
	}
}

func TestDialPinnedViaPivotRejectsOutOfScopeResolvedAddress(t *testing.T) {
	p := pivotPolicy(t)
	p.DialVia = func(context.Context, string, int, string) (net.Conn, netip.Addr, error) {
		client, server := net.Pipe()
		_ = server.Close()
		return client, netip.MustParseAddr("10.20.1.5"), nil
	}
	conn, _, err := p.DialPinned(context.Background(), "a.allowed.example", 443, "https-connect")
	if conn != nil {
		_ = conn.Close()
		t.Fatal("DialPinned returned a connection for an out-of-scope pivot answer")
	}
	if err == nil || !strings.Contains(err.Error(), "outside task scope") {
		t.Fatalf("DialPinned = %v, want an out-of-scope denial", err)
	}
}

func TestDialPinnedViaPivotRejectsChangedLiteralAddress(t *testing.T) {
	p := pivotPolicy(t)
	p.DialVia = func(context.Context, string, int, string) (net.Conn, netip.Addr, error) {
		client, server := net.Pipe()
		_ = server.Close()
		return client, netip.MustParseAddr("10.10.1.9"), nil
	}
	conn, _, err := p.DialPinned(context.Background(), "10.10.1.5", 443, "http")
	if conn != nil {
		_ = conn.Close()
		t.Fatal("DialPinned returned a connection after the pivot changed a literal target")
	}
	if err == nil || !strings.Contains(err.Error(), "different address") {
		t.Fatalf("DialPinned = %v, want a literal-target denial", err)
	}
}

func TestDialPinnedViaPivotRequiresResolvedAddress(t *testing.T) {
	p := pivotPolicy(t)
	p.DialVia = func(context.Context, string, int, string) (net.Conn, netip.Addr, error) {
		client, server := net.Pipe()
		_ = server.Close()
		return client, netip.Addr{}, nil
	}
	conn, _, err := p.DialPinned(context.Background(), "a.allowed.example", 443, "http")
	if conn != nil {
		_ = conn.Close()
		t.Fatal("DialPinned returned a connection without a resolved address")
	}
	if err == nil || !strings.Contains(err.Error(), "did not report") {
		t.Fatalf("DialPinned = %v, want a missing-address denial", err)
	}
}
