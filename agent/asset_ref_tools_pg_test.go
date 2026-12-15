package agent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func seedAgentAssetRefs(t *testing.T, d *db.DB, taskID int64) (int64, int64, int64) {
	t.Helper()
	stamp := time.Now().UnixNano()
	companyA, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Agent refs A %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	companyB, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Agent refs B %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Companies().DeleteCompanyWithAssets(companyA, true)
		_, _ = d.Companies().DeleteCompanyWithAssets(companyB, true)
	})
	scopeA, err := d.AssetPlanes().ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	scopeB, err := d.AssetPlanes().ResolveOwnerScope("", companyB, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO task_scope(task_id, kind, company_id, approved_by_operator, source)
VALUES ($1,'company',$2,true,'manual')`, taskID, companyA); err != nil {
		t.Fatal(err)
	}
	insertRef := func(scopeID int64, suffix string) int64 {
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1,'intranet','host',$2,'DC01') RETURNING id`,
			scopeID, fmt.Sprintf("agent-host-%d-%s", stamp, suffix)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	return insertRef(scopeA.ID, "a"), insertRef(scopeB.ID, "b"), companyA
}

func parseToolNodeID(t *testing.T, output, prefix string) int64 {
	t.Helper()
	trimmed := strings.TrimSpace(output)
	if strings.HasPrefix(trimmed, "{") {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if err := json.Unmarshal([]byte(trimmed), &body); err != nil || len(body.IDs) != 1 || body.IDs[0] <= 0 {
			t.Fatalf("unexpected tool output %q: %v", output, err)
		}
		return body.IDs[0]
	}
	raw := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("unexpected tool output %q: %v", output, err)
	}
	return id
}

func TestAssetRefIDSchemas(t *testing.T) {
	tools := NewToolSet(nil, "")
	assertProp := func(t *testing.T, props map[string]any, field string) {
		t.Helper()
		if props[field] == nil {
			t.Fatalf("schema missing %s", field)
		}
	}

	intentProps := tools.addIntent().InputSchema()["properties"].(map[string]any)
	assertProp(t, intentProps, "asset_ref_ids")

	factProps := tools.recordFact().InputSchema()["properties"].(map[string]any)
	facts := factProps["facts"].(map[string]any)
	factItemProps := facts["items"].(map[string]any)["properties"].(map[string]any)
	assertProp(t, factItemProps, "asset_ref_ids")

	hintProps := tools.addHint().InputSchema()["properties"].(map[string]any)
	assertProp(t, hintProps, "asset_ref_ids")
	hintItemProps := hintProps["hints"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	assertProp(t, hintItemProps, "asset_ref_ids")

	findingProps := tools.addFinding().InputSchema()["properties"].(map[string]any)
	assertProp(t, findingProps, "asset_ref_ids")
}

func TestAssetRefIDPropagationThroughExplorationTools(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTaskWithOptions("cross-plane refs", "test", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	refA, refB, _ := seedAgentAssetRefs(t, d, task.ID)

	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(d.Assets(), d.Companies())

	intentOut := callGuardTool(t, tools.addIntent(), fmt.Sprintf(
		`{"summary":"Inspect the internal host","asset_ref_ids":[%d]}`, refA))
	if intentOut.IsError {
		t.Fatalf("add_intent: %s", intentOut.Flatten())
	}
	intentID := parseToolNodeID(t, intentOut.Flatten(), "intent created:")

	factOut := callGuardTool(t, tools.recordFact(), fmt.Sprintf(
		`{"facts":[{"summary":"The internal host is reachable on SMB","asset_ref_ids":[%d]}]}`, refA))
	if factOut.IsError {
		t.Fatalf("record_fact: %s", factOut.Flatten())
	}
	factID := parseToolNodeID(t, factOut.Flatten(), "fact recorded:")

	hintOut := callGuardTool(t, tools.addHint(), fmt.Sprintf(
		`{"text":"Pivot through the internal host","asset_ref_ids":[%d]}`, refA))
	if hintOut.IsError {
		t.Fatalf("add_hint: %s", hintOut.Flatten())
	}
	hintID := parseToolNodeID(t, hintOut.Flatten(), "hint added:")

	links, err := store.NodeAssetRefs([]int64{intentID, factID, hintID})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{intentID, factID, hintID} {
		if len(links[id]) != 1 || links[id][0] != refA {
			t.Fatalf("node %d asset refs = %v, want [%d]", id, links[id], refA)
		}
	}

	before, err := store.ListByKind(db.KindIntent, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the negative path explicit below: a cross-company ref must be
	// refused before a node is created.
	out := callGuardTool(t, tools.addIntent(), fmt.Sprintf(
		`{"summary":"Cross-company should fail","asset_ref_ids":[%d]}`, refB))
	if !out.IsError || !strings.Contains(out.Flatten(), "company scope") {
		t.Fatalf("cross-company ref was accepted: %s", out.Flatten())
	}
	after, err := store.ListByKind(db.KindIntent, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("rejected intent changed node count: before=%d after=%d", len(before), len(after))
	}

	out = callGuardTool(t, tools.addHint(), `{"text":"invalid ref","asset_ref_ids":[0]}`)
	if !out.IsError || !strings.Contains(out.Flatten(), "positive integer") {
		t.Fatalf("non-positive ref was accepted: %s", out.Flatten())
	}
}
