package agent

import (
	"net"
	"net/netip"
	"sync"

	"github.com/LCUstiEcho/suncrow-legacy-agent/egress"
)

// activeProxyTarget is one established upstream connection opened by a tunnel
// task stream. Scope updates must be able to close these connections without
// waiting for the task to issue another request.
type activeProxyTarget struct {
	host     string
	port     int
	resolved netip.Addr
	conn     net.Conn
}

type activeProxyRegistry struct {
	mu     sync.Mutex
	byTask map[string]map[*activeProxyTarget]struct{}
}

func newActiveProxyRegistry() *activeProxyRegistry {
	return &activeProxyRegistry{byTask: map[string]map[*activeProxyTarget]struct{}{}}
}

func (r *activeProxyRegistry) add(taskID string, target *activeProxyTarget) {
	if r == nil || target == nil || taskID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	set := r.byTask[taskID]
	if set == nil {
		set = map[*activeProxyTarget]struct{}{}
		r.byTask[taskID] = set
	}
	set[target] = struct{}{}
}

func (r *activeProxyRegistry) remove(taskID string, target *activeProxyTarget) {
	if r == nil || target == nil || taskID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	set := r.byTask[taskID]
	delete(set, target)
	if len(set) == 0 {
		delete(r.byTask, taskID)
	}
}

// closeOutOfScope closes every established upstream for taskID that the new
// policy no longer permits. The relay sees EOF and tears down the client side.
func (r *activeProxyRegistry) closeOutOfScope(
	taskID string, policy *egress.EgressPolicy,
) int {
	if r == nil || policy == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	closed := 0
	for target := range r.byTask[taskID] {
		if policy.AllowsResolvedTarget(target.host, target.resolved) {
			continue
		}
		_ = target.conn.Close()
		closed++
	}
	return closed
}

// closeTask closes all connections for a task. A worker bridge does not parse
// the target, so it closes every active bridge connection and lets the task
// reconnect through the tunnel with the new scope revision.
func (r *activeProxyRegistry) closeTask(taskID string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	closed := 0
	for target := range r.byTask[taskID] {
		_ = target.conn.Close()
		closed++
	}
	return closed
}

// reconcile makes the live upstream set match a full snapshot. Tasks that no
// longer have a reservation lose every connection; retained tasks keep only
// connections the replacement policy still allows.
func (r *activeProxyRegistry) reconcile(
	policies map[string]*egress.EgressPolicy,
) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	closed := 0
	for taskID, targets := range r.byTask {
		policy := policies[taskID]
		for target := range targets {
			if policy != nil && policy.AllowsResolvedTarget(target.host, target.resolved) {
				continue
			}
			_ = target.conn.Close()
			closed++
		}
	}
	return closed
}
