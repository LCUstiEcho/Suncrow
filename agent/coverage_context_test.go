package agent

import (
	"context"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

// ToolResolve re-injects bound domain tools from the server-level registry,
// including the coverage-only tools a task base dropped via DropCoverageTools.
// AugmentTools must re-apply the run's coverage flag to the final list.
func TestAugmentToolsDropsCoverageOnlyToolsWhenRunHasCoverageOff(t *testing.T) {
	oldResolve, oldAugment := ToolResolve(), ToolAugment()
	t.Cleanup(func() {
		SetToolResolve(oldResolve)
		SetToolAugment(oldAugment)
	})
	SetToolAugment(nil)
	SetToolResolve(func(_ context.Context, _ string, tools []actool.CoreTool) []actool.CoreTool {
		return append(append([]actool.CoreTool{}, tools...), dummyTool("record_coverage"), dummyTool("list_untested_assets"))
	})
	base := []actool.CoreTool{dummyTool("Read")}

	off, _, closeOff := AugmentTools(WithCoverageEnabled(context.Background(), false), "worker", base)
	closeOff()
	if got := toolNameSet(off); got["record_coverage"] || got["list_untested_assets"] {
		t.Fatalf("coverage-off run kept coverage-only tools: %v", got)
	} else if !got["Read"] {
		t.Fatalf("coverage-off run lost a non-coverage tool: %v", got)
	}

	on, _, closeOn := AugmentTools(WithCoverageEnabled(context.Background(), true), "worker", base)
	closeOn()
	if got := toolNameSet(on); !got["record_coverage"] || !got["list_untested_assets"] {
		t.Fatalf("coverage-on run lost coverage tools: %v", got)
	}

	// No flag recorded: the list stays as built (chat runs, other roles).
	plain, _, closePlain := AugmentTools(context.Background(), "worker", base)
	closePlain()
	if got := toolNameSet(plain); !got["record_coverage"] || !got["list_untested_assets"] {
		t.Fatalf("run without a coverage flag had tools dropped: %v", got)
	}
}
