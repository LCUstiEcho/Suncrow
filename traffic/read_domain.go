package traffic

import (
	"context"
	"errors"
	"fmt"
)

// readTaskIDsKey carries the server-owned task reading domain of one agent run.
// Host tools are shared across agents, so the domain travels with the run
// context instead of tool arguments; a model can never widen it.
type readTaskIDsKey struct{}

// WithReadTaskIDs attaches the task reading domain to ctx. Non-positive ids are
// dropped and duplicates collapse; an empty set leaves ctx unchanged, so a run
// without a task context fails closed instead of scanning every task.
func WithReadTaskIDs(ctx context.Context, ids []int64) context.Context {
	clean := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return ctx
	}
	return context.WithValue(ctx, readTaskIDsKey{}, clean)
}

// ReadTaskIDsFrom returns a copy of the task reading domain attached to ctx.
func ReadTaskIDsFrom(ctx context.Context) []int64 {
	if ctx == nil {
		return nil
	}
	ids, _ := ctx.Value(readTaskIDsKey{}).([]int64)
	if len(ids) == 0 {
		return nil
	}
	return append([]int64(nil), ids...)
}

var errNoReadDomain = errors.New("traffic analysis requires a task reading domain, but this run has no task context; refusing to scan captured traffic across tasks")

// readTaskID resolves the single task a host-scoped analyzer may read. Running
// with no domain or with several source tasks fails closed rather than merging
// unrelated captures.
func readTaskID(ctx context.Context) (int64, error) {
	ids := ReadTaskIDsFrom(ctx)
	switch len(ids) {
	case 0:
		return 0, errNoReadDomain
	case 1:
		return ids[0], nil
	default:
		return 0, fmt.Errorf("traffic analysis reading domain spans %d tasks; refusing to merge captured traffic across tasks", len(ids))
	}
}
