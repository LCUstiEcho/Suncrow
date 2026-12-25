package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/agent"
)

func TestAccessToolBindingsExcludeTasklessChat(t *testing.T) {
	for key, agents := range accessToolBindings {
		for _, a := range agents {
			if a == "auto" || a == "pentest" {
				t.Errorf("%s default-bound to task-less chat agent %s (agents=%v)", key, a, agents)
			}
		}
	}
	for _, key := range []string{"access_list", "access_get", "access_c2_list"} {
		agents := accessToolBindings[key]
		if len(agents) != 1 || agents[0] != "worker" {
			t.Errorf("%s default agents = %v, want [worker]", key, agents)
		}
	}
}

func TestAutoAndPentestTaskToolUnbindMigration(t *testing.T) {
	pg := openToolsPG(t)
	wireTools(pg, nil)
	t.Cleanup(func() { agent.SetToolResolve(nil) })
	s := &Server{m: &Manager{pg: pg}}
	// Make sure every tool row exists even on a fresh CI database.
	s.seedOrchestrationTools()

	const flag = "auto_task_tool_unbind_v1"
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

	type savedRow struct {
		desc    string
		schema  json.RawMessage
		agents  json.RawMessage
		enabled bool
	}
	originals := map[string]savedRow{}
	for _, key := range autoTaskOnlyTools {
		row, err := pg.GetTool(key)
		if err != nil {
			t.Fatal(err)
		}
		if row == nil {
			t.Fatalf("tool %s not seeded in test DB", key)
		}
		originals[key] = savedRow{row.Description, append(json.RawMessage(nil), row.Schema...), mustJSON(row.Agents), row.Enabled}
		k := key
		t.Cleanup(func() {
			o := originals[k]
			_ = pg.UpdateTool(k, o.desc, o.schema, o.agents, o.enabled)
		})
	}

	// Simulate the old defaults: both task-less chat agents bound to every task-only tool.
	if err := pg.AddAgentToToolBinding("auto", autoTaskOnlyTools); err != nil {
		t.Fatal(err)
	}
	if err := pg.AddAgentToToolBinding("pentest", autoTaskOnlyTools); err != nil {
		t.Fatal(err)
	}

	s.seedAutoTaskToolUnbind()

	for _, key := range autoTaskOnlyTools {
		row, err := pg.GetTool(key)
		if err != nil || row == nil {
			t.Fatalf("reload %s: %v", key, err)
		}
		for _, a := range row.Agents {
			if a == "auto" || a == "pentest" {
				t.Errorf("%s still bound to task-less chat agent %s after migration: %v", key, a, row.Agents)
			}
		}
	}
	if v, _, _ := pg.GetSetting(flag); v != "true" {
		t.Fatalf("unbind flag = %q, want true", v)
	}

	// One-shot: a deliberate re-bind after the migration is kept on the next startup.
	if err := pg.AddAgentToToolBinding("auto", []string{"report_finding"}); err != nil {
		t.Fatal(err)
	}
	s.seedAutoTaskToolUnbind()
	row, err := pg.GetTool("report_finding")
	if err != nil || row == nil {
		t.Fatalf("reload report_finding: %v", err)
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

func TestUpdateFindingReportNodeIDParamMigration(t *testing.T) {
	pg := openToolsPG(t)
	wireTools(pg, nil)
	t.Cleanup(func() { agent.SetToolResolve(nil) })
	s := &Server{m: &Manager{pg: pg}}
	s.seedOrchestrationTools()
	const flag = "update_finding_report_node_id_param_v1"

	row, err := pg.GetTool("update_finding_report")
	if err != nil || row == nil {
		t.Fatalf("update_finding_report missing: %v", err)
	}
	origDesc := row.Description
	origSchema := append(json.RawMessage(nil), row.Schema...)
	origAgents := mustJSON(row.Agents)
	origEnabled := row.Enabled
	t.Cleanup(func() { _ = pg.UpdateTool("update_finding_report", origDesc, origSchema, origAgents, origEnabled) })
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

	// Simulate an old row: no finding_node_id, required [finding_id, report],
	// plus a user-edited description and a user-added property.
	var schema map[string]any
	if err := json.Unmarshal(row.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	props, _ := schema["properties"].(map[string]any)
	delete(props, "finding_node_id")
	props["user_note"] = map[string]any{"type": "string", "description": "operator addition"}
	schema["required"] = []any{"finding_id", "report"}
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.UpdateTool("update_finding_report", "user description", json.RawMessage(raw), origAgents, true); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`DELETE FROM settings WHERE key=$1`, flag); err != nil {
		t.Fatal(err)
	}

	s.seedUpdateFindingReportNodeIDParam()

	got, err := pg.GetTool("update_finding_report")
	if err != nil || got == nil {
		t.Fatalf("reload update_finding_report: %v", err)
	}
	if got.Description != "user description" {
		t.Errorf("user description overwritten: %q", got.Description)
	}
	var gotSchema map[string]any
	if err := json.Unmarshal(got.Schema, &gotSchema); err != nil {
		t.Fatal(err)
	}
	gotProps, _ := gotSchema["properties"].(map[string]any)
	if _, ok := gotProps["finding_node_id"]; !ok {
		t.Error("finding_node_id property was not added")
	}
	if _, ok := gotProps["user_note"]; !ok {
		t.Error("user-added property was dropped")
	}
	req, _ := gotSchema["required"].([]any)
	if len(req) != 1 || req[0] != "report" {
		t.Errorf("required = %v, want [report]", req)
	}
}

func TestSeededToolDefaultsNeverBindTaskOnlyToolsToTasklessChat(t *testing.T) {
	// Every orchestration/platform tool whose handler needs a task context must
	// have a default binding list free of the task-less chat agents.
	keys := []string{
		"update_finding_report", "get_finding_traffic", "bind_finding_traffic",
		"ask_operator", "inspect_image", "solve_captcha", "mcp_status", "list_tasks",
	}
	for _, key := range keys {
		agents := defaultAgentsForSeededTool(key)
		if !isAutoTaskOnlyTool(key) {
			continue
		}
		for _, a := range agents {
			if a == "auto" || a == "pentest" {
				t.Errorf("%s default binding includes task-less chat agent %s: %v", key, a, agents)
			}
		}
	}
	want := map[string][]string{
		"update_finding_report": {"reporter"},
		"bind_finding_traffic":  {"reporter"},
		"get_finding_traffic":   {"reporter", "worker", "planner", "mainagent"},
		"ask_operator":          {"worker"},
		"inspect_image":         {"worker"},
		"solve_captcha":         {"worker"},
		"mcp_status":            {"auto", "worker", "pentest"},
		"list_tasks":            {"auto"},
	}
	for key, exp := range want {
		got := defaultAgentsForSeededTool(key)
		if strings.Join(got, ",") != strings.Join(exp, ",") {
			t.Errorf("defaultAgentsForSeededTool(%q) = %v, want %v", key, got, exp)
		}
	}
}

func TestUpdateFindingReportAcceptsFindingNodeIDAndLegacyAlias(t *testing.T) {
	s, f, _ := trafficEvidenceServer(t)
	ctx := findingTaskContext(t, s, f.NodeID)
	call := func(body string) (string, bool) {
		t.Helper()
		res, err := s.toolUpdateFindingReport().Call(ctx, json.RawMessage(body), &actool.ToolContext{})
		if err != nil {
			t.Fatal(err)
		}
		return res.Flatten(), res.IsError
	}

	// The explicit parameter works and the reply names both ids.
	msg, isErr := call(fmt.Sprintf(`{"finding_node_id":%d,"report":"## by node id"}`, f.NodeID))
	if isErr {
		t.Fatalf("finding_node_id rejected: %q", msg)
	}
	if want := fmt.Sprintf("finding_node_id=%d finding_id=%d", f.NodeID, f.FindingID); !strings.Contains(msg, want) {
		t.Errorf("reply %q missing %q", msg, want)
	}
	// The legacy alias keeps working.
	if msg, isErr := call(fmt.Sprintf(`{"finding_id":%d,"report":"## by legacy alias"}`, f.NodeID)); isErr {
		t.Fatalf("legacy finding_id rejected: %q", msg)
	}
	// Both, with the same value, are accepted.
	if msg, isErr := call(fmt.Sprintf(`{"finding_node_id":%d,"finding_id":%d,"report":"## both same"}`, f.NodeID, f.NodeID)); isErr {
		t.Fatalf("matching finding_node_id/finding_id rejected: %q", msg)
	}
	// Disagreeing values are refused instead of silently picking one.
	if msg, isErr := call(fmt.Sprintf(`{"finding_node_id":%d,"finding_id":%d,"report":"## clash"}`, f.NodeID, f.NodeID+1)); !isErr || !strings.Contains(msg, "disagree") {
		t.Errorf("disagreeing ids not refused: isErr=%v %q", isErr, msg)
	}
	// Neither id is an error that names the expected parameter.
	if msg, isErr := call(`{"report":"## no id"}`); !isErr || !strings.Contains(msg, "finding_node_id is required") {
		t.Errorf("missing id not refused with finding_node_id hint: isErr=%v %q", isErr, msg)
	}
}
