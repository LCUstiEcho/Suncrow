package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
)

// goals runs through ToolResolve since §5.3: its three tools must be bound to
// "goals" in the tools table, and an existing DB must receive add_task_scope
// through the one-time seedGoalsAddTaskScopeBinding migration.
func TestGoalsToolsAreBoundInTheToolsTable(t *testing.T) {
	pg := openToolsPG(t)
	wireTools(pg, nil)
	t.Cleanup(func() { agent.SetToolResolve(nil) })
	s := &Server{m: &Manager{pg: pg}}
	s.seedOrchestrationTools()

	for _, key := range []string{"set_goals", "set_constraints", "add_task_scope"} {
		row, err := pg.GetTool(key)
		if err != nil || row == nil {
			t.Fatalf("%s row missing: %v", key, err)
		}
		found := false
		for _, a := range row.Agents {
			if a == "goals" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s is not bound to goals in the tools table: %v", key, row.Agents)
		}
	}

	// Simulate an old DB: drop the binding and clear the migration flag, then
	// run the seeder again — goals must be rebound.
	const flag = "goals_add_task_scope_binding_v1"
	prevVal, prevOK, err := pg.GetSetting(flag)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if prevOK {
			_ = pg.SetSetting(flag, prevVal)
		} else {
			_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, flag)
		}
	})
	if err := pg.RemoveAgentFromTool("goals", "add_task_scope"); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`DELETE FROM settings WHERE key=$1`, flag); err != nil {
		t.Fatal(err)
	}
	s.seedOrchestrationTools()
	row, err := pg.GetTool("add_task_scope")
	if err != nil || row == nil {
		t.Fatalf("add_task_scope row missing after migration: %v", err)
	}
	found := false
	for _, a := range row.Agents {
		if a == "goals" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("migration did not rebind add_task_scope to goals: %v", row.Agents)
	}
}
