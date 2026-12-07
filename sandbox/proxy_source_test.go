package sandbox

import (
	"net/netip"
	"testing"
)

func TestSourceAllowed(t *testing.T) {
	allowed := []netip.Prefix{
		netip.MustParsePrefix("172.20.5.0/24"),
		netip.MustParsePrefix("fd00:20::/64"),
	}
	tests := []struct {
		name   string
		remote string
		allow  []netip.Prefix
		want   bool
	}{
		{name: "empty allowlist permits", remote: "192.0.2.10:1234", want: true},
		{name: "ipv4 in range", remote: "172.20.5.9:41000", allow: allowed, want: true},
		{name: "ipv4 outside range", remote: "172.20.6.9:41000", allow: allowed, want: false},
		{name: "ipv4-mapped remote is unmapped", remote: "[::ffff:172.20.5.9]:41000", allow: allowed, want: true},
		{name: "ipv6 in range", remote: "[fd00:20::7]:41000", allow: allowed, want: true},
		{name: "malformed remote", remote: "not-an-address", allow: allowed, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceAllowed(tc.remote, tc.allow); got != tc.want {
				t.Fatalf("sourceAllowed(%q) = %v, want %v", tc.remote, got, tc.want)
			}
		})
	}
}
