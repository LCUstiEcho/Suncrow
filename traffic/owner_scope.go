package traffic

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// TaskHostScopeResolver reports whether host is inside the task's current
// operator-approved scope. The server injects a database-backed resolver so a
// revoked or narrowed grant takes effect on the very next read; a stale
// snapshot must never keep a host readable.
type TaskHostScopeResolver func(ctx context.Context, taskID int64, host string) (bool, error)

// SetTaskHostScopeResolver installs the resolver used by the host-scoped traffic
// analysis tools and the pair tools' exchange host check. Passing nil removes it
// and makes every one of those tools fail closed.
func (t *Traffic) SetTaskHostScopeResolver(fn TaskHostScopeResolver) {
	if t == nil {
		return
	}
	if fn == nil {
		t.taskHostScope.Store(nil)
		return
	}
	t.taskHostScope.Store(&fn)
}

var errNoTaskHostScope = errors.New("traffic analysis requires an operator-approved host scope for the task, but no scope resolver is configured; refusing to read captured traffic")

// requireTaskHostScope asks the server-owned resolver whether host (a bare
// host, host:port, or URL) is inside taskID's current operator-approved scope.
// A missing resolver, a lookup error, or an unparsable host all fail closed.
func (t *Traffic) requireTaskHostScope(ctx context.Context, taskID int64, host string) error {
	if t == nil {
		return errNoTaskHostScope
	}
	fn := t.taskHostScope.Load()
	if fn == nil || *fn == nil {
		return errNoTaskHostScope
	}
	hostName, _, err := normalizeSearchHost(host)
	if err != nil {
		return err
	}
	hostName = strings.TrimSuffix(hostName, ".")
	if hostName == "" {
		return fmt.Errorf("cannot determine the host to check against the task's approved scope: %q", host)
	}
	ok, err := (*fn)(ctx, taskID, hostName)
	if err != nil {
		return fmt.Errorf("verify host %q against the task's approved scope: %w", hostName, err)
	}
	if !ok {
		return fmt.Errorf("host %q is not in the task's current operator-approved scope; refusing to read captured traffic outside the approved scope", hostName)
	}
	return nil
}
