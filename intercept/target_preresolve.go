package intercept

import (
	"context"
	"net/netip"
	"strings"
	"time"
)

// preResolvedTarget records a name the caller already resolved and checked
// before the connection reached PinnedDialer. The sandbox egress policy is such
// a caller: it resolves the name through its own resolver, applies the private
// address rules, and hands the dialer a fixed address.
//
// The gate must still decide on the name: an operator grant is written for a
// domain, and an IP literal cannot be matched against it. The mapping lets the
// gate keep the name as the target while comparing, pinning and dialing only
// the address the caller already resolved, so no second lookup can answer
// differently between the policy check and the gate decision.
type preResolvedTarget struct {
	host string
	ip   string
	at   time.Time
}

type preResolvedKey struct{}

// WithPreResolvedTarget marks ctx as carrying a name resolved to ip by an
// upstream egress check. Callers must pass the address they actually intend to
// dial; the gate ignores the mapping when the dial address does not match.
func WithPreResolvedTarget(ctx context.Context, host, ip string) context.Context {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if host == "" || err != nil {
		return ctx
	}
	if _, _, ok := normalizeHost(host, true); !ok {
		return ctx
	}
	return context.WithValue(ctx, preResolvedKey{}, preResolvedTarget{
		host: host,
		ip:   addr.Unmap().String(),
		at:   time.Now().UTC(),
	})
}

func preResolvedFromContext(ctx context.Context) (preResolvedTarget, bool) {
	p, ok := ctx.Value(preResolvedKey{}).(preResolvedTarget)
	return p, ok && p.host != "" && p.ip != ""
}
