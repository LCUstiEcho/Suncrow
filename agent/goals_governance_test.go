package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

// The goals run now goes through the shared AugmentTools/ToolResolve assembly
// (§5.3): the resolver is called with agentKey "goals", description/schema
// overrides reach the model request, and a resolver that drops set_goals makes
// the run fail fast instead of spinning.
func TestGoalsRunHonoursToolResolve(t *testing.T) {
	ts := guardTaskStore(t)
	old := ToolResolve()
	t.Cleanup(func() { SetToolResolve(old) })

	t.Run("resolver sees the goals agent and overrides reach the model", func(t *testing.T) {
		var seenKey string
		var seenNames []string
		SetToolResolve(func(_ context.Context, agentKey string, tools []actool.CoreTool) []actool.CoreTool {
			seenKey = agentKey
			out := make([]actool.CoreTool, 0, len(tools))
			for _, tl := range tools {
				seenNames = append(seenNames, tl.Name())
				if tl.Name() == "set_goals" {
					tl = DecorateTool(tl, "OVERRIDDEN set_goals description", nil)
				}
				out = append(out, tl)
			}
			return out
		})
		prov := &scriptedDecomposerProvider{turns: [][]llm.StreamEvent{
			toolCallTurn("tc_1", "set_goals", `{"goals":[{"text":"Confirm auth bypass"}]}`),
			plainTextTurn("Done."),
		}}
		if _, err := DecomposeGoals(t.Context(), prov, t.TempDir(), "Audit admin panel", "", nil, ts, 0, nil); err != nil {
			t.Fatalf("decompose: %v", err)
		}
		if seenKey != "goals" {
			t.Fatalf("resolver got agentKey %q, want goals", seenKey)
		}
		joined := strings.Join(seenNames, ",")
		if !strings.Contains(joined, "set_goals") || !strings.Contains(joined, "set_constraints") {
			t.Fatalf("resolver did not see the decomposer base tools: %v", seenNames)
		}
		overridden := false
		for _, tl := range prov.reqs[0].Tools {
			if tl.Name == "set_goals" && strings.Contains(tl.Description, "OVERRIDDEN set_goals description") {
				overridden = true
			}
		}
		if !overridden {
			t.Fatalf("description override did not reach the model request: %+v", prov.reqs[0].Tools)
		}
	})

	t.Run("dropping set_goals fails fast with an actionable error", func(t *testing.T) {
		SetToolResolve(func(_ context.Context, _ string, tools []actool.CoreTool) []actool.CoreTool {
			out := tools[:0:0]
			for _, tl := range tools {
				if tl.Name() == "set_goals" {
					continue
				}
				out = append(out, tl)
			}
			return out
		})
		prov := &scriptedDecomposerProvider{turns: [][]llm.StreamEvent{plainTextTurn("never")}}
		if _, err := DecomposeGoals(t.Context(), prov, t.TempDir(), "Audit admin panel", "", nil, ts, 0, nil); !errors.Is(err, ErrGoalDecompositionSetGoalsUnavailable) {
			t.Fatalf("err = %v, want ErrGoalDecompositionSetGoalsUnavailable", err)
		}
		if prov.calls() != 0 {
			t.Fatalf("model was called %d times although set_goals was unavailable", prov.calls())
		}
	})

	t.Run("add_task_scope prompt tail follows the resolved tool list", func(t *testing.T) {
		d := testDB(t)
		task, err := d.CreateTaskWithOptions("goals governance", "scope", db.TaskCreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
		taskID := task.ID
		store := d.Exploration(task.ExplorationID)

		dropScope := true
		SetToolResolve(func(_ context.Context, _ string, tools []actool.CoreTool) []actool.CoreTool {
			if !dropScope {
				return tools
			}
			out := tools[:0:0]
			for _, tl := range tools {
				if tl.Name() == "add_task_scope" {
					continue
				}
				out = append(out, tl)
			}
			return out
		})
		sysOf := func() string {
			prov := &scriptedDecomposerProvider{turns: [][]llm.StreamEvent{
				toolCallTurn("tc_1", "set_goals", `{"goals":[{"text":"Confirm auth bypass"}]}`),
				plainTextTurn("Done."),
			}}
			if _, err := DecomposeGoals(t.Context(), prov, t.TempDir(), "Audit admin panel", "", d.Assets(), store, taskID, nil); err != nil {
				t.Fatalf("decompose: %v", err)
			}
			if len(prov.reqs) == 0 || len(prov.reqs[0].Messages) == 0 {
				t.Fatalf("no request captured")
			}
			return strings.Join(prov.reqs[0].System, "\n\n")
		}
		// Reset the store's goal nodes between runs so the second pass starts clean.
		resetGoals := func() {
			nodes, err := store.ListByKind(db.KindGoal, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range nodes {
				_, _ = d.Exec(`DELETE FROM exploration_nodes WHERE id=$1`, n.ID)
			}
		}
		withoutScope := sysOf()
		dropScope = false
		resetGoals()
		withScope := sysOf()
		if strings.Contains(withoutScope, "Extra duty: register the test asset scope") {
			t.Errorf("scope tail was appended although add_task_scope was resolved away")
		}
		if !strings.Contains(withScope, "Extra duty: register the test asset scope") {
			t.Errorf("scope tail is missing although add_task_scope is available")
		}
	})
}

// filterGoalsTools keeps only the three decomposer tools even when ToolResolve
// (or a future injector) returns something else.
func TestFilterGoalsToolsKeepsAllowlistOnly(t *testing.T) {
	ts := &ToolSet{}
	in := []actool.CoreTool{ts.setGoals(), ts.setConstraints(), ts.addTaskScope(), ts.listAssets()}
	got := filterGoalsTools(in)
	if len(got) != 3 {
		t.Fatalf("filterGoalsTools kept %d tools, want 3", len(got))
	}
	for _, tl := range got {
		if !goalDecomposerTools[tl.Name()] {
			t.Errorf("filterGoalsTools kept %q outside the allowlist", tl.Name())
		}
	}
}
