package sandbox

import (
	"net/netip"
	"slices"
	"testing"
)

// policyAdmits reports whether an egress ipBlock of the policy admits addr.
// NetworkPolicy rules add up, so one admitting block is enough.
func policyAdmits(pol map[string]any, addr netip.Addr) bool {
	for _, rule := range dig(pol, "spec", "egress").([]any) {
		for _, peer := range dig(rule, "to").([]any) {
			blk, ok := dig(peer, "ipBlock").(map[string]any)
			if !ok || !netip.MustParsePrefix(blk["cidr"].(string)).Contains(addr) {
				continue
			}
			ex, _ := blk["except"].([]string)
			if !slices.ContainsFunc(ex, func(e string) bool { return netip.MustParsePrefix(e).Contains(addr) }) {
				return true
			}
		}
	}
	return false
}

// NAT64 (64:ff9b::/96) reaches the IPv4 address in its low 32 bits, so an IPv6
// scope covering it must not reach the IPv4 ranges the proxy denies.
func TestKubeNAT64FormsOfDeniedRangesAreNeverReachable(t *testing.T) {
	for _, c := range []struct{ v4, want string }{
		{"0.0.0.0/0", "64:ff9b::/96"},
		{"0.0.0.0/8", "64:ff9b::/104"},
		{"10.1.2.3/8", "64:ff9b::a00:0/104"},
		{"127.0.0.0/8", "64:ff9b::7f00:0/104"},
		{"224.0.0.0/4", "64:ff9b::e000:0/100"},
		{"169.254.0.0/16", "64:ff9b::a9fe:0/112"},
		{"168.63.129.16/32", "64:ff9b::a83f:8110/128"},
	} {
		if got := nat64Prefix(netip.MustParsePrefix(c.v4)).String(); got != c.want {
			t.Errorf("nat64Prefix(%s) = %s, want %s", c.v4, got, c.want)
		}
	}

	f, srv := newFakeKubeAPI(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "192.0.2.1")
	b := newTestKubeBackend(t, f, srv, func(c *KubeConfig) {
		c.ClusterCIDRs = []string{"10.42.0.0/16", "fd00:42::/56"}
		c.ProxyDeniedCIDRs = []string{"198.51.100.0/24"}
	})
	never := mustParsePrefixes(ParseCSV(b.neverList()))
	v4 := mustParsePrefixes(b.cfg.ProxyDeniedCIDRs)
	for _, p := range never {
		if p.Addr().Is4() {
			v4 = append(v4, p)
		}
	}
	for _, p := range v4 {
		n := nat64Prefix(p)
		if !slices.ContainsFunc(never, func(q netip.Prefix) bool {
			return q.Bits() <= n.Bits() && q.Contains(n.Addr())
		}) {
			t.Errorf("never-list lacks %s, the NAT64 form of %s", n, p)
		}
	}

	kt := &kubeTask{taskID: "t1", hash: kubeTaskHash("t1")}
	pub := netip.MustParseAddr("64:ff9b::cb00:710a") // 203.0.113.10
	pol := b.proxyPolicyObj("suncrow-p-"+kt.hash, kt, []string{"::/0"})
	if !policyAdmits(pol, pub) {
		t.Fatal("Kubernetes policy does not admit the public NAT64 address")
	}
	for _, a := range []string{
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b::a9fe:a9fe",
		"64:ff9b::c633:6401", "64:ff9b::a2a:1",
	} {
		if policyAdmits(pol, netip.MustParseAddr(a)) {
			t.Errorf("Kubernetes policy admits denied NAT64 address %s", a)
		}
	}
}
