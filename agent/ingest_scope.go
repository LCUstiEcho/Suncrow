package agent

import "context"

type ingestAllowedCompaniesKey struct{}

type ingestAllowedCompaniesValue struct {
	companies []int64
}

// WithIngestAllowedCompanies injects the operator-authorized company scope for
// a task-less AI run. The server sets this from the authenticated operator or
// from the triggering task(s); model input can never set or widen it. An
// explicit empty list stays fail closed.
func WithIngestAllowedCompanies(ctx context.Context, ids []int64) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	clean := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	return context.WithValue(ctx, ingestAllowedCompaniesKey{}, ingestAllowedCompaniesValue{companies: clean})
}

func ingestAllowedCompaniesFromContext(ctx context.Context) ([]int64, bool) {
	if ctx == nil {
		return nil, false
	}
	value, ok := ctx.Value(ingestAllowedCompaniesKey{}).(ingestAllowedCompaniesValue)
	if !ok {
		return nil, false
	}
	return append([]int64(nil), value.companies...), true
}
