package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

// TestBuiltinToolSeeds ensures the catalog builds from a nil-store ToolSet without
// panicking, has stable keys, unions agent bindings, and carries real descriptions.
func TestBuiltinToolSeeds(t *testing.T) {
	seeds := BuiltinToolSeeds()
	if len(seeds) == 0 {
		t.Fatal("no seeds")
	}
	byKey := map[string]ToolSeed{}
	for _, s := range seeds {
		if s.Key == "" || s.Desc == "" {
			t.Errorf("seed %q missing key/desc", s.Key)
		}
		byKey[s.Key] = s
	}
	// record_fact is bound to worker (also mainagent, which can log confirmed facts).
	rf, ok := byKey["record_fact"]
	hasWorker := false
	for _, a := range rf.Agents {
		if a == "worker" {
			hasWorker = true
		}
	}
	if !ok || !hasWorker {
		t.Errorf("record_fact agents = %v, want to include worker", rf.Agents)
	}
	// add_task_scope is bound to the planner (deliberate scope widening).
	if ts, ok := byKey["add_task_scope"]; !ok || len(ts.Agents) == 0 {
		t.Errorf("add_task_scope not seeded / has no agent binding: %v", ts.Agents)
	}
	// SDK generic tools (incl. sleep, now part of DefaultTools) are deliberately NOT
	// seeded — every agent owns them; they flow through ToolResolve untouched.
	for _, k := range []string{"Bash", "Read", "Write", "Edit", "Grep", "sleep"} {
		if _, ok := byKey[k]; ok {
			t.Errorf("SDK tool %q should not be seeded", k)
		}
	}
}

// TestAddCompanyScopeDefaultBinding: add_company_scope is a global company-scope
// write (it may create the company and re-attributes assets for every task), so
// the default binding is auto only. Task-level roles keep add_task_scope instead;
// the server registry still carries the tool so Auto receives it when its row
// binds it.
func TestAddCompanyScopeDefaultBinding(t *testing.T) {
	ts := NewToolSet(nil, "")
	for _, tc := range []struct {
		role  string
		tools []actool.CoreTool
	}{
		{"planner", ts.PlannerTools()},
		{"mainagent", ts.MainAgentTools()},
		{"worker", ts.WorkerTools()},
	} {
		if toolNameSet(tc.tools)["add_company_scope"] {
			t.Errorf("%s tool set must not include add_company_scope by default", tc.role)
		}
	}
	for role, tools := range map[string][]actool.CoreTool{
		"planner":   ts.PlannerTools(),
		"mainagent": ts.MainAgentTools(),
	} {
		if !toolNameSet(tools)["add_task_scope"] {
			t.Errorf("%s lost add_task_scope", role)
		}
	}
	if !toolNameSet(ts.AllDomainTools())["add_company_scope"] {
		t.Error("AllDomainTools must keep add_company_scope so Auto keeps receiving it")
	}
	for _, s := range BuiltinToolSeeds() {
		if s.Key != "add_company_scope" {
			continue
		}
		if len(s.Agents) != 1 || s.Agents[0] != "auto" {
			t.Errorf("add_company_scope default agents = %v, want [auto]", s.Agents)
		}
		return
	}
	t.Fatal("add_company_scope not seeded")
}

// TestTaskOnlyToolsNotDefaultBoundToTasklessChat pins §5.2: auto and pentest run
// as task-less chat agents, so task-context-only tools must not be default-bound
// to them (their handlers refuse without RunInfo.TaskID / an exploration store).
// The task roles keep them; pentest keeps the asset-store tools that do work in
// chat.
func TestTaskOnlyToolsNotDefaultBoundToTasklessChat(t *testing.T) {
	seeds := map[string][]string{}
	for _, s := range BuiltinToolSeeds() {
		seeds[s.Key] = s.Agents
	}
	hasAgent := func(key, role string) bool {
		for _, a := range seeds[key] {
			if a == role {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct{ key, role string }{
		{"report_finding", "auto"},
		{"report_finding", "pentest"},
		{"list_findings", "pentest"},
		{"save_task_credential", "pentest"},
		{"list_task_credentials", "pentest"},
	} {
		if _, ok := seeds[tc.key]; !ok {
			t.Fatalf("%s not seeded", tc.key)
		}
		if hasAgent(tc.key, tc.role) {
			t.Errorf("%s must not be default-bound to task-less %s (agents=%v)", tc.key, tc.role, seeds[tc.key])
		}
	}
	for _, tc := range []struct{ key, role string }{
		{"report_finding", "worker"},
		{"report_finding", "planner"},
		{"report_finding", "mainagent"},
		{"save_task_credential", "worker"},
		{"list_task_credentials", "worker"},
	} {
		if !hasAgent(tc.key, tc.role) {
			t.Errorf("%s lost its %s default binding (agents=%v)", tc.key, tc.role, seeds[tc.key])
		}
	}
	for _, key := range []string{"list_assets", "get_asset_context", "insert_assets", "ingest_asset_observations", "list_companies"} {
		if !hasAgent(key, "pentest") {
			t.Errorf("pentest lost chat-capable asset tool %s (agents=%v)", key, seeds[key])
		}
	}
}

// TestObjDropsBlankRequired: obj never emits a blank required name, and omits the
// "required" key entirely when no real name is left.
func TestObjDropsBlankRequired(t *testing.T) {
	if got, ok := obj(map[string]any{}, "")["required"]; ok {
		t.Errorf(`obj(props, "") required = %v, want no required key`, got)
	}
	got, _ := obj(map[string]any{}, " ", "x")["required"].([]string)
	if len(got) != 1 || got[0] != "x" {
		t.Errorf(`obj(props, " ", "x") required = %v, want [x]`, got)
	}
}

// TestListTaskCredentialsSchemaHasNoBlankRequired guards the seeded schema of the
// parameterless list_task_credentials tool: "required": [""] is rejected by strict
// providers, which fails every worker run.
func TestListTaskCredentialsSchemaHasNoBlankRequired(t *testing.T) {
	for _, s := range BuiltinToolSeeds() {
		if s.Key != "list_task_credentials" {
			continue
		}
		raw, err := json.Marshal(s.Schema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("schema %s: %v", raw, err)
		}
		for _, r := range schema.Required {
			if strings.TrimSpace(r) == "" {
				t.Errorf("blank required entry in schema %s", raw)
			}
		}
		return
	}
	t.Fatal("list_task_credentials not seeded")
}

// TestDecorateToolInjectsDefaults verifies a schema "default" fills a missing param
// before the underlying handler runs, and an explicitly-provided value is kept.
func TestDecorateToolInjectsDefaults(t *testing.T) {
	var seen map[string]any
	base := actool.Build(actool.Spec{
		Name: "probe", Description: "orig",
		Run: func(_ context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			_ = json.Unmarshal(in, &seen)
			return actool.Text("ok"), nil
		},
	})
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"limit": map[string]any{"type": "integer", "description": "n", "default": float64(3)},
		"q":     map[string]any{"type": "string", "description": "query"},
	}}
	dec := DecorateTool(base, "new desc", schema)
	if dec.Description() != "new desc" {
		t.Errorf("description = %q", dec.Description())
	}

	// limit omitted → default 3 injected; q kept.
	if _, err := dec.Call(context.Background(), json.RawMessage(`{"q":"x"}`), nil); err != nil {
		t.Fatal(err)
	}
	if seen["limit"] != float64(3) || seen["q"] != "x" {
		t.Errorf("injected = %v, want limit=3 q=x", seen)
	}

	// limit provided → default does NOT override.
	if _, err := dec.Call(context.Background(), json.RawMessage(`{"limit":9}`), nil); err != nil {
		t.Fatal(err)
	}
	if seen["limit"] != float64(9) {
		t.Errorf("limit = %v, want 9 (no override)", seen["limit"])
	}
}

// list_scan_profiles is the discovery half of the one-shot scan tools: only the
// agents that can create a scan job get it by default, and it is a read-only
// panel-configuration read (no task context needed).
func TestListScanProfilesToolBindings(t *testing.T) {
	ts := NewToolSet(nil, "")
	if !toolNameSet(ts.PlannerTools())["list_scan_profiles"] ||
		!toolNameSet(ts.MainAgentTools())["list_scan_profiles"] {
		t.Fatal("planner and mainagent must default-bind list_scan_profiles")
	}
	for _, tc := range []struct {
		role  string
		tools []actool.CoreTool
	}{
		{"worker", ts.WorkerTools()},
	} {
		if toolNameSet(tc.tools)["list_scan_profiles"] {
			t.Errorf("%s must not default-bind list_scan_profiles", tc.role)
		}
	}
	var agents []string
	for _, s := range BuiltinToolSeeds() {
		if s.Key == "list_scan_profiles" {
			agents = s.Agents
			break
		}
	}
	bound := map[string]bool{}
	for _, a := range agents {
		bound[a] = true
	}
	if len(agents) != 2 || !bound["mainagent"] || !bound["planner"] {
		t.Fatalf("list_scan_profiles seed agents = %v, want [mainagent planner]", agents)
	}
	if sc, ok := BuiltinToolScope("list_scan_profiles"); !ok || sc.Scope != ToolScopeChatCapable {
		t.Fatalf("list_scan_profiles scope = %+v (classified=%v), want chat-capable", sc, ok)
	}
}
