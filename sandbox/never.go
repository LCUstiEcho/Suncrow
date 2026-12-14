package sandbox

import (
	"net/netip"
	"slices"
	"strings"
)

// neverCIDRs are never reachable through a task's proxy, whatever its scope, in
// both backends. It includes the unspecified addresses (0.0.0.0/8, ::), which
// reach the proxy's own host, and IPv4-mapped IPv6. Each backend adds its own
// networks and the NAT64 forms of the denied IPv4 ranges (withNAT64Never).
var neverCIDRs = []string{
	"0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "168.63.129.16/32", "100.100.100.200/32",
	"::/128", "::1/128", "::ffff:0:0/96", "fe80::/10", "fd00:ec2::254/128", "fd20:ce::254/128",
}

// nat64WKP is the NAT64 well-known prefix (RFC 6052): a NAT64 gateway connects
// 64:ff9b::a.b.c.d to the IPv4 address a.b.c.d.
var nat64WKP = netip.MustParsePrefix("64:ff9b::/96")

// nat64Prefix returns the NAT64 form of the IPv4 prefix p: its address in the
// low 32 bits of 64:ff9b::/96, and a prefix length 96 bits longer.
func nat64Prefix(p netip.Prefix) netip.Prefix {
	b := nat64WKP.Addr().As16()
	v4 := p.Masked().Addr().As4()
	copy(b[12:], v4[:])
	return netip.PrefixFrom(netip.AddrFrom16(b), 96+p.Bits())
}

// withNAT64Never returns never with the NAT64 form of each denied range appended,
// and the IPv4 ranges the proxy's public rule must except. A scope covering
// 64:ff9b::/96 would otherwise reach a denied IPv4 range through NAT64. RFC 6052
// does not allow that prefix for non-global IPv4.
func withNAT64Never(never, extraDenied []netip.Prefix) (_, denied []netip.Prefix) {
	denied = mustParsePrefixes(DefaultProxyDeniedCIDRs)
	for _, p := range append(slices.Clone(never), extraDenied...) {
		if p.Addr().Is4() && !slices.ContainsFunc(denied, func(d netip.Prefix) bool {
			return d.Bits() <= p.Bits() && d.Contains(p.Addr())
		}) {
			denied = append(denied, p)
		}
	}
	for _, p := range denied {
		never = append(never, nat64Prefix(p))
	}
	return never, denied
}

// joinPrefixes is the SUNCROW_NEVER_CIDRS form of ps.
func joinPrefixes(ps []netip.Prefix) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return strings.Join(out, ",")
}
