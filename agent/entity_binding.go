package agent

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// canonicalEntityHost normalizes a host taken from a structured binding (an
// asset anchor or observation_scope.host). Unlike the removed free-text
// extraction it does not require domain syntax, so short intranet hostnames and
// IPv6 literals stay intact. Blank or malformed input returns "".
func canonicalEntityHost(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		raw = raw[i+3:]
	}
	if cut := strings.IndexAny(raw, "/?# \t\r\n"); cut >= 0 {
		raw = raw[:cut]
	}
	if at := strings.LastIndexByte(raw, '@'); at >= 0 {
		raw = raw[at+1:]
	}
	if host, _, err := splitHostPortLoose(raw); err == nil && host != "" {
		raw = host
	}
	raw = strings.Trim(raw, "[]")
	raw = strings.TrimRight(raw, ".")
	if raw == "" || strings.ContainsAny(raw, " \t\r\n/?#@") {
		return ""
	}
	return raw
}

// hostCoversHost reports whether a structured anchor bound to parent is a
// consistent binding for a narrower observation on child: the same host, or a
// domain anchor that covers its subdomain. The reverse (scope broader than the
// anchor) is not compatible.
func hostCoversHost(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	if parent == child {
		return true
	}
	if _, err := netip.ParseAddr(parent); err == nil {
		return false
	}
	return strings.HasSuffix(child, "."+parent)
}

// strictNodeHostSet returns the canonical host set a node is strictly bound to:
// the hosts resolved from its recorded asset anchors plus, for a fact, the
// declared observation_scope.host. Free text is never parsed. When the declared
// host contradicts the anchored hosts, the binding is refused (nil) so consumers
// surface a gap instead of picking a side.
func strictNodeHostSet(n *db.Node, anchorHosts []string) []string {
	if n == nil {
		return nil
	}
	hosts := map[string]bool{}
	for _, raw := range anchorHosts {
		if h := canonicalEntityHost(raw); h != "" {
			hosts[h] = true
		}
	}
	var declared string
	if n.Kind == db.KindFact {
		if _, scope := decodePayloadScope(n.Payload); scope != nil {
			declared = canonicalEntityHost(scope.Host)
		}
	}
	if declared != "" {
		switch {
		case len(hosts) == 0:
			hosts[declared] = true
		case hosts[declared]:
			// The declared host is one of the anchored hosts.
		default:
			// A domain anchor covers its subdomain, so a narrower observation
			// under every anchor is consistent and narrows to the declared host.
			allCovers := true
			for h := range hosts {
				if !hostCoversHost(h, declared) {
					allCovers = false
					break
				}
			}
			if !allCovers {
				return nil
			}
			hosts = map[string]bool{declared: true}
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	out := make([]string, 0, len(hosts))
	for h := range hosts {
		out = append(out, h)
	}
	slices.Sort(out)
	return out
}

// strictNodeHost returns the single host a node is strictly bound to, or ""
// when the binding is missing, ambiguous or contradictory.
func strictNodeHost(n *db.Node, anchorHosts []string) string {
	hosts := strictNodeHostSet(n, anchorHosts)
	if len(hosts) != 1 {
		return ""
	}
	return hosts[0]
}
