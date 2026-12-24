package server

import (
	"encoding/json"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
)

// delete_assets_by_host is never bound to Auto by default, and an existing DB
// whose default still carries the binding loses it once (§5.17). A deliberate
// re-bind by the operator is kept on the next startup.
func TestDeleteAssetsByHostLeavesAutoDefaults(t *testing.T) {
	for _, k := range platformToolKeys {
		if k == "delete_assets_by_host" {
			t.Fatal("delete_assets_by_host must not be in platformToolKeys")
		}
	}
	if got := defaultAgentsForSeededTool("delete_assets_by_host"); len(got) != 0 {
		t.Fatalf("default agents for delete_assets_by_host = %v, want none", got)
	}

	pg := openToolsPG(t)
	wireTools(pg, nil)
	t.Cleanup(func() { agent.SetToolResolve(nil) })
	s := &Server{m: &Manager{pg: pg}}
	s.seedOrchestrationTools()

	row, err := pg.GetTool("delete_assets_by_host")
	if err != nil || row == nil {
		t.Fatalf("delete_assets_by_host not seeded: %v", err)
	}
	origDesc := row.Description
	origSchema := append(json.RawMessage(nil), row.Schema...)
	origAgents := mustJSON(row.Agents)
	origEnabled := row.Enabled
	t.Cleanup(func() {
		_ = pg.UpdateTool("delete_assets_by_host", origDesc, origSchema, origAgents, origEnabled)
	})
	for _, a := range row.Agents {
		if a == "auto" {
			t.Fatalf("fresh seeding bound delete_assets_by_host to auto: %v", row.Agents)
		}
	}

	const flag = "destructor_tool_unbind_v1"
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
	if _, err := pg.Exec(`DELETE FROM settings WHERE key=$1`, flag); err != nil {
		t.Fatal(err)
	}

	// Simulate an old DB whose Auto default still holds the binding.
	if err := pg.AddAgentToToolBinding("auto", []string{"delete_assets_by_host"}); err != nil {
		t.Fatal(err)
	}
	s.seedDestructorToolUnbind()
	row, err = pg.GetTool("delete_assets_by_host")
	if err != nil || row == nil {
		t.Fatalf("reload delete_assets_by_host: %v", err)
	}
	for _, a := range row.Agents {
		if a == "auto" {
			t.Fatalf("auto still bound after migration: %v", row.Agents)
		}
	}
	if v, _, _ := pg.GetSetting(flag); v != "true" {
		t.Fatalf("unbind flag = %q, want true", v)
	}

	// One-shot: a deliberate re-bind after the migration is kept.
	if err := pg.AddAgentToToolBinding("auto", []string{"delete_assets_by_host"}); err != nil {
		t.Fatal(err)
	}
	s.seedDestructorToolUnbind()
	row, err = pg.GetTool("delete_assets_by_host")
	if err != nil || row == nil {
		t.Fatalf("reload delete_assets_by_host: %v", err)
	}
	kept := false
	for _, a := range row.Agents {
		if a == "auto" {
			kept = true
		}
	}
	if !kept {
		t.Fatal("a deliberate re-bind after the one-shot migration was stripped again")
	}
}
