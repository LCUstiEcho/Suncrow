package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func capabilityProofFixture(t *testing.T, trafficID string) (*db.DB, *db.Task, *db.ExplorationStore, *ToolSet) {
	t.Helper()
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("capability proof", "exercise effective capability verification", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	ts := d.Exploration(task.ExplorationID)
	tsx := NewToolSet(ts, "planner")
	tsx.SetTaskID(task.ID)
	tsx.SetTaskTrafficChecker(func(_ context.Context, taskID int64, id string) (bool, error) {
		return taskID == task.ID && trafficID != "" && id == trafficID, nil
	})
	t.Cleanup(ResetCapabilityStrictMode)
	return d, task, ts, tsx
}

func trustedOrdersFact(t *testing.T, ts *db.ExplorationStore, assetID int64, host string) int64 {
	t.Helper()
	const output = "uid=0(root) gid=0(root) groups=0(root)"
	stepID := appendTrustedPlatformResult(t, ts, 0, "list_scan_results", output)
	id, err := ts.AddNode(db.KindFact, map[string]any{
		"summary":                "orders endpoint answered as root",
		"evidence":               output,
		"source":                 factSourceToolOutput,
		"confidence":             "observed",
		"provenance":             factProvenanceRecorded,
		"provenance_activity_id": stepID,
		"outcome":                "verified",
		"test_dimension":         "sqli",
		"observation_scope":      map[string]any{"host": host},
	}, 0, "confirmed", "worker-1", []int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func capabilityNode(t *testing.T, ts *db.ExplorationStore, id int64) *db.Node {
	t.Helper()
	n, err := ts.GetNode(id)
	if err != nil || n == nil {
		t.Fatalf("capability node %d: %v", id, err)
	}
	return n
}

// A capability cannot be verified by a node from another task, by another
// capability, or by its own persisted verified=true snapshot.
func TestCapabilityProofRejectsCrossTaskCapabilityChainsAndLegacy(t *testing.T) {
	ctx := context.Background()
	d, _, ts, tsx := capabilityProofFixture(t, "")

	other, err := d.CreateTaskWithOptions("other task", "provider of foreign evidence", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(other.ID) })
	foreignFact := addGuardNode(t, d.Exploration(other.ExplorationID), db.KindFact, map[string]any{"summary": "foreign observation"}, "confirmed")

	body, _ := json.Marshal(map[string]any{
		"status": "held", "holder": "u", "verb": "read", "object": "sqli",
		"evidence": "x", "confidence": "observed", "proving_ids": []int64{foreignFact},
	})
	if res := callGuardTool(t, tsx.recordCapability(), string(body)); !res.IsError || !strings.Contains(res.Flatten(), "of this task") {
		t.Fatalf("cross-task proving_id must be refused at record time: %s", res.Flatten())
	}

	// Legacy rows written before the gate: capability-as-proof, cross-task
	// proof and a stale verified=true flag must all be re-derived as unverified.
	legacyPayload := func(proving ...int64) map[string]any {
		p := map[string]any{
			"subtype": db.FactSubtypeCapability, "status": "held", "holder": "u", "verb": "read",
			"object": "sqli", "evidence": "claimed", "confidence": "observed", "verified": true,
		}
		if len(proving) > 0 {
			p["proving_ids"] = proving
		}
		return p
	}
	selfID, err := ts.AddNode(db.KindFact, legacyPayload(), 0, "confirmed", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	mutualID, err := ts.AddNode(db.KindFact, legacyPayload(selfID), 0, "confirmed", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	foreignID, err := ts.AddNode(db.KindFact, legacyPayload(foreignFact), 0, "confirmed", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Citing another capability through the tool is rejected outright.
	body, _ = json.Marshal(map[string]any{
		"status": "held", "holder": "u", "verb": "read", "object": "sqli",
		"evidence": "x", "confidence": "observed", "proving_ids": []int64{selfID},
	})
	if res := callGuardTool(t, tsx.recordCapability(), string(body)); !res.IsError || !strings.Contains(res.Flatten(), "capability node") {
		t.Fatalf("capability-as-proof must be refused at record time: %s", res.Flatten())
	}

	nodes := []*db.Node{capabilityNode(t, ts, selfID), capabilityNode(t, ts, mutualID), capabilityNode(t, ts, foreignID)}
	verdicts, aerr := tsx.assessCapabilities(ctx, nodes)
	if aerr != nil {
		t.Fatal(aerr)
	}
	for _, n := range nodes {
		v := verdicts[n.ID]
		if v.Effective {
			t.Fatalf("legacy capability %d with verified=true must not be effectively verified: %+v", n.ID, v)
		}
	}
	if !strings.Contains(verdicts[mutualID].reason(), "cannot prove a capability") {
		t.Fatalf("capability-as-proof reason missing: %s", verdicts[mutualID].reason())
	}
	if !strings.Contains(verdicts[foreignID].reason(), "not a node of this task") {
		t.Fatalf("cross-task proving node reason missing: %s", verdicts[foreignID].reason())
	}
}

// traffic_refs are corroboration only: each must exist in the task, be on the
// claim host and stay inside the operator-approved scope, and even then they
// cannot verify a capability without base evidence.
func TestCapabilityProofTrafficRefsRequireTaskScopeAndHost(t *testing.T) {
	ctx := context.Background()
	d, task, ts, tsx := capabilityProofFixture(t, "ex-cap-1")
	assetID := seedFindingAsset(t, d, task, "https://prov.example.test/api/orders")
	factID := trustedOrdersFact(t, ts, assetID, "prov.example.test")

	record := func(provingIDs []int64, refs []string) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"status": "held", "holder": "u", "verb": "read", "object": "sqli",
			"evidence": "recorded", "confidence": "observed",
			"proving_ids": provingIDs, "traffic_refs": refs, "asset_ids": []int64{assetID},
		})
		res := callGuardTool(t, tsx.recordCapability(), string(body))
		if res.IsError {
			t.Fatalf("record_capability failed: %s", res.Flatten())
		}
		var out struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	assess := func(id int64) capabilityVerdict {
		t.Helper()
		verdicts, err := tsx.assessCapabilities(ctx, []*db.Node{capabilityNode(t, ts, id)})
		if err != nil {
			t.Fatal(err)
		}
		return verdicts[id]
	}

	// Missing host/scope checkers fail closed.
	withRef := record([]int64{factID}, []string{"ex-cap-1"})
	if v := assess(withRef); v.Effective || !strings.Contains(v.reason(), "traffic host verification is unavailable") {
		t.Fatalf("traffic_ref without host checker must fail closed: %+v", v)
	}
	tsx.SetTaskTrafficHostChecker(func(_ context.Context, taskID int64, id string) (string, bool, error) {
		return "prov.example.test", taskID == task.ID && id == "ex-cap-1", nil
	})
	if v := assess(withRef); v.Effective || !strings.Contains(v.reason(), "scope verification is unavailable") {
		t.Fatalf("traffic_ref without scope checker must fail closed: %+v", v)
	}
	tsx.SetTaskHostScopeChecker(func(_ context.Context, taskID int64, host string) (bool, error) {
		return taskID == task.ID && host == "prov.example.test", nil
	})
	if v := assess(withRef); !v.Effective {
		t.Fatalf("fact proof plus a task-owned in-scope same-host traffic_ref must verify: %+v", v)
	}

	// traffic_refs alone never establish a capability.
	refOnly := record(nil, []string{"ex-cap-1"})
	if v := assess(refOnly); v.Effective || !strings.Contains(v.reason(), "traffic_refs only corroborate") {
		t.Fatalf("traffic_ref without base proof must not verify: %+v", v)
	}

	// A traffic_ref outside the approved scope fails the claim.
	tsx.SetTaskHostScopeChecker(func(context.Context, int64, string) (bool, error) { return false, nil })
	if v := assess(withRef); v.Effective || !strings.Contains(v.reason(), "outside the current operator-approved scope") {
		t.Fatalf("out-of-scope traffic_ref must fail: %+v", v)
	}

	// A traffic_ref on another host fails the claim.
	tsx.SetTaskHostScopeChecker(func(context.Context, int64, string) (bool, error) { return true, nil })
	tsx.SetTaskTrafficHostChecker(func(context.Context, int64, string) (string, bool, error) {
		return "other.example.test", true, nil
	})
	if v := assess(withRef); v.Effective || !strings.Contains(v.reason(), "does not match capability host") {
		t.Fatalf("cross-host traffic_ref must fail: %+v", v)
	}
}

// A finding proves only a vulnerability-derived capability for the same
// structured host: it needs task-scoped proof/verification traffic and an
// object matching the finding's vulnerability class.
func TestCapabilityProofFindingRequiresTaskScopedProofRoleAndClass(t *testing.T) {
	ctx := context.Background()
	d, task, ts, tsx := capabilityProofFixture(t, "ex-cap-1")
	assetID := seedFindingAsset(t, d, task, "https://prov.example.test/api/orders")
	rec := seedProvenFinding(t, d, task, "ex-cap-1", "https://prov.example.test/api/orders", []int64{assetID})

	record := func(object string) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"status": "held", "holder": "member_session", "verb": "read_orders", "object": object,
			"evidence": "traffic proof of the vulnerability", "confidence": "observed",
			"proving_ids": []int64{rec.NodeID}, "asset_ids": []int64{assetID},
		})
		res := callGuardTool(t, tsx.recordCapability(), string(body))
		if res.IsError {
			t.Fatalf("record_capability failed: %s", res.Flatten())
		}
		var out struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	assess := func(id int64) capabilityVerdict {
		t.Helper()
		verdicts, err := tsx.assessCapabilities(ctx, []*db.Node{capabilityNode(t, ts, id)})
		if err != nil {
			t.Fatal(err)
		}
		return verdicts[id]
	}

	valid := record("sqli")
	if v := assess(valid); !v.Effective {
		t.Fatalf("proof-valid finding of the same class and host must verify: %+v", v)
	}

	wrongClass := record("xss")
	if v := assess(wrongClass); v.Effective || !strings.Contains(v.reason(), "does not match finding") {
		t.Fatalf("a sqli finding must not verify an xss capability claim: %+v", v)
	}

	// Demoting the only binding to baseline traffic invalidates the previously
	// verified capability on the next recomputation.
	if _, err := d.Exec(`UPDATE finding_traffic_bindings SET role='baseline' WHERE finding_id=$1`, rec.FindingID); err != nil {
		t.Fatal(err)
	}
	if v := assess(valid); v.Effective {
		t.Fatalf("baseline traffic must not count as proof after role change: %+v", v)
	}
}

// graph_overview, unlocked chains, stagnation and prove_goal share the same
// effective verdict: a legacy verified=true capability is never recommended or
// counted as progress, while genuine task-local evidence flows through all
// consumers.
func TestCapabilityProofConsumersShareEffectiveVerdict(t *testing.T) {
	ctx := context.Background()
	d, task, ts, tsx := capabilityProofFixture(t, "")
	assetID := seedFindingAsset(t, d, task, "https://cap.example.test/api/orders")
	factID := trustedOrdersFact(t, ts, assetID, "cap.example.test")
	goalID := addGuardNode(t, ts, db.KindGoal, map[string]any{"text": "read orders"}, "open")
	operatorAcceptGoal(t, ts, goalID, &db.GoalAcceptance{
		Kind: db.GoalAcceptanceCapability, Dimension: "sqli", Host: "cap.example.test",
	})

	record := func(payload map[string]any) int64 {
		t.Helper()
		body, _ := json.Marshal(payload)
		res := callGuardTool(t, tsx.recordCapability(), string(body))
		if res.IsError {
			t.Fatalf("record_capability failed: %s", res.Flatten())
		}
		var out struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	base := func(status, object string) map[string]any {
		return map[string]any{
			"status": status, "holder": "user_a", "verb": "read", "object": object,
			"evidence": "claim", "confidence": "observed", "asset_ids": []int64{assetID},
		}
	}
	requiredID := record(base("required", "invoices"))
	legacyID := record(base("held", "orders"))
	validPayload := base("held", "sqli")
	validPayload["proving_ids"] = []int64{factID}
	validID := record(validPayload)

	ov := tsx.graphOverviewData()
	held, _ := ov["capabilities_held"].([]map[string]any)
	byID := map[int64]map[string]any{}
	for _, m := range held {
		id, _ := m["id"].(int64)
		byID[id] = m
	}
	if m := byID[legacyID]; m == nil || m["verified"] != false || m["unverified_reason"] == nil {
		t.Fatalf("legacy capability must be shown as unverified with a reason: %+v", m)
	}
	if m := byID[validID]; m == nil || m["verified"] != true {
		t.Fatalf("valid capability must be shown as effectively verified: %+v", m)
	}

	chains, _ := ov["unlocked_chains"].([]UnlockedChain)
	bridges := 0
	for _, c := range chains {
		if c.RuleID == "capability_bridge" {
			bridges++
			if len(c.EvidenceIDs) < 2 || c.EvidenceIDs[0] != validID || c.EvidenceIDs[1] != requiredID {
				t.Fatalf("bridge must come from the effectively verified capability: %+v", c)
			}
		}
		if c.RuleID == "capability_gap" && strings.Contains(strings.Join(c.Prerequisites, " "), "ambiguous_held_candidates") {
			t.Fatalf("the unverified legacy capability must not compete as a held candidate: %+v", c)
		}
	}
	if bridges != 1 {
		t.Fatalf("want exactly one capability_bridge, got %d: %+v", bridges, chains)
	}

	verdicts, aerr := tsx.assessCapabilities(ctx, []*db.Node{capabilityNode(t, ts, legacyID), capabilityNode(t, ts, validID)})
	if aerr != nil {
		t.Fatal(aerr)
	}
	effective := map[int64]bool{legacyID: verdicts[legacyID].Effective, validID: verdicts[validID].Effective}
	if factNodeIsGain(capabilityNode(t, ts, legacyID), effective, nil) {
		t.Fatal("unverified legacy capability must not count as stagnation progress")
	}
	if !factNodeIsGain(capabilityNode(t, ts, validID), effective, nil) {
		t.Fatal("effectively verified capability must still count as stagnation progress")
	}

	prove := func(ev int64) string {
		body, _ := json.Marshal(map[string]any{"goal_id": goalID, "evidence_id": ev, "reason": "x"})
		return callGuardTool(t, tsx.proveGoal(), string(body)).Flatten()
	}
	if out := prove(legacyID); !strings.Contains(out, "unverified") {
		t.Fatalf("prove_goal must refuse the legacy capability: %s", out)
	}
	if st := nodeState(t, ts, goalID); st != "open" {
		t.Fatalf("goal must stay open after a refused capability: %s", st)
	}
	if out := prove(validID); strings.Contains(out, "refused") {
		t.Fatalf("prove_goal must accept the effectively verified capability: %s", out)
	}
	if st := nodeState(t, ts, goalID); st != "met" {
		t.Fatalf("goal must be met by the verified capability: %s", st)
	}
}
