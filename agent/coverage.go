package agent

import (
	"context"
	"log/slog"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

// coverageOn reports whether asset-coverage tools stay available for this task.
// A nil store is the historical default (enabled). A database error is logged and
// treated as enabled so a transient read failure does not drop the tools mid-run.
func coverageOn(as *db.AssetStore, taskID int64) bool {
	if as == nil {
		return true
	}
	enabled, err := as.CoverageEnabled(taskID)
	if err != nil {
		slog.Warn("[coverage] reading the coverage flag failed; leaving coverage on", "task_id", taskID, "err", err)
		return true
	}
	return enabled
}

type coverageEnabledKey struct{}

// WithCoverageEnabled records on ctx whether the asset-coverage feature is on
// for this run. Task runs that computed coverageOn() attach the flag so
// AugmentTools can keep the coverage-only tools out of the final list even when
// ToolResolve re-injects bound domain tools from the server-level registry.
func WithCoverageEnabled(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, coverageEnabledKey{}, enabled)
}

// CoverageEnabledFromContext reports the flag WithCoverageEnabled recorded. ok
// is false when the run did not record one; the tool list is then left as built.
func CoverageEnabledFromContext(ctx context.Context) (enabled, ok bool) {
	enabled, ok = ctx.Value(coverageEnabledKey{}).(bool)
	return enabled, ok
}

// dropCoverageOnlyTools removes the coverage-only tools from tools, keeping order.
func dropCoverageOnlyTools(tools []actool.CoreTool) []actool.CoreTool {
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		if coverageOnlyTools[tool.Name()] {
			continue
		}
		out = append(out, tool)
	}
	return out
}

// The default worker/planner templates tell the model to pass record_coverage
// (and to require that artifact before declaring a route space exhausted). With
// the coverage feature off those tools are not in the tool list, so the run's
// system prompt carries a code-owned override; it also covers DB-edited bodies
// that still contain the default wording.
const coverageOffWorkerNote = "\n\n**Asset coverage is off for this task**: record_coverage and list_untested_assets are not available and must not be called. Ignore any earlier instruction to pass record_coverage; judge whether a route space is exhausted from the evidence itself."

const coverageOffPlannerNote = "\n\n**Asset coverage is off for this task**: record_coverage and list_untested_assets are not available to you or to workers. Ignore any earlier instruction that requires a worker record_coverage artifact before declaring a route space exhausted; judge completeness from the evidence itself."
