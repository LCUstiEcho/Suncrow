package agent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/traffic"
)

func TestRecordFactSharedCaptureDoesNotProveGoalPG(t *testing.T) {
	const (
		shared      = "6379/tcp open  redis redis_version:2.3"
		exchangeID  = "fixture-exchange-from-task-a"
		foreignURL  = "https://shared.example.test/task-a-resource"
		foreignBody = "unquoted response text from task A"
	)
	a, b := guardTaskStore(t), guardTaskStore(t)
	intentA := addGuardNode(t, a, db.KindIntent, map[string]any{"text": "read the shared service"}, "running")
	intentB := addGuardNode(t, b, db.KindIntent, map[string]any{"text": "check the shared service locally"}, "running")
	appendRow := func(store *db.ExplorationStore, intent int64, worker, kind, detail string) int64 {
		t.Helper()
		step, err := store.AppendActivity(db.Activity{NodeID: &intent, Worker: worker, Kind: kind, Detail: detail})
		if err != nil {
			t.Fatal(err)
		}
		return step
	}
	ownStep := appendTrustedScanRecord(t, b, intentB, "nmap -p 6379 10.9.9.9", shared)
	steps, _, err := b.ActivityList(&intentB, 0, 10)
	if err != nil {
		t.Fatalf("task B activity: %v", err)
	}
	seenStep := false
	for _, st := range steps {
		if st.ID == ownStep {
			seenStep = true
		}
	}
	if !seenStep {
		t.Fatalf("task B activity list %v does not contain the recorded result %d", steps, ownStep)
	}
	worker := NewToolSet(b, "worker-b")
	worker.SetOwnerNode(intentB)
	planner := NewToolSet(b, "planner")
	// Read the stored record, list its compact view, and try to prove a fresh goal.
	check := func(quote, source, wantSource, wantProv, wantConfidence string, wantStep int64, wantState, wantRefusal string) map[string]any {
		t.Helper()
		input := fmt.Sprintf(`{"summary":%q,"evidence":%q,"source":%q,"confidence":"observed","outcome":"verified","test_dimension":"service-version","observation_scope":{"host":"shared.example.test"}}`, quote, quote, source)
		result := callGuardTool(t, worker.recordFact(), input)
		factID, err := strconv.ParseInt(strings.TrimPrefix(result.Flatten(), "fact recorded: "), 10, 64)
		if result.IsError || err != nil {
			t.Fatalf("record_fact: %s", result.Flatten())
		}
		fact, err := b.GetNode(factID)
		if err != nil || fact == nil {
			t.Fatalf("read fact %d: %v", factID, err)
		}
		var payload map[string]any
		if err := json.Unmarshal(fact.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		list := callReadJSON(t, planner.listFacts(), `{"limit":1}`).(map[string]any)["facts"].([]any)
		if len(list) != 1 || list[0].(map[string]any)["id"] != float64(factID) {
			t.Fatalf("list_facts did not return new fact %d: %v", factID, list)
		}
		for _, view := range []map[string]any{payload, list[0].(map[string]any)} {
			if view["source"] != wantSource || view["provenance"] != wantProv {
				t.Errorf("%q source/provenance = %v/%v, want %s/%s", quote, view["source"], view["provenance"], wantSource, wantProv)
			}
			if wantStep > 0 && view["provenance_activity_id"] != float64(wantStep) {
				t.Errorf("%q refers to activity %v, want %d", quote, view["provenance_activity_id"], wantStep)
			}
			if _, present := view["provenance_activity_id"]; wantStep == 0 && present {
				t.Errorf("uncorroborated quote %q retained an activity reference", quote)
			}
			if _, present := view["provenance_traffic_id"]; present {
				t.Errorf("fact %d has an unscoped traffic reference", factID)
			}
			encoded, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			for _, foreign := range []string{exchangeID, foreignURL, foreignBody} {
				if strings.Contains(string(encoded), foreign) {
					t.Errorf("fact %d exposes %q", factID, foreign)
				}
			}
		}
		goal := addGuardNode(t, b, db.KindGoal, map[string]any{"text": quote}, "open")
		operatorAcceptGoal(t, b, goal, &db.GoalAcceptance{
			Kind: db.GoalAcceptanceObservation, Dimension: "service-version", Host: "shared.example.test",
		})
		proof := callGuardTool(t, planner.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"verify the observation"}`, goal, factID))
		if proof.IsError != (wantState != "met") || nodeState(t, b, goal) != wantState || payload["confidence"] != wantConfidence {
			t.Errorf("%q: prove_goal %q, state %s, confidence %v; want state %s, confidence %s", quote, proof.Flatten(), nodeState(t, b, goal), payload["confidence"], wantState, wantConfidence)
		}
		if wantRefusal != "" && !strings.Contains(proof.Flatten(), wantRefusal) {
			t.Errorf("expected a %q refusal for %q, got %s", wantRefusal, quote, proof.Flatten())
		}
		return payload
	}

	// Task B recorded ownStep (kind=tool_result) locally: task-scoped tool_output
	// stays provenance=recorded_activity tied to ownStep, NEVER gains
	// captured_traffic or provenance_traffic_id from Task A's shared proxy store.
	shellFact := func() map[string]any {
		return check(shared, "tool_output", "tool_output", factProvenanceRecorded, "observed", ownStep, "met", "")
	}
	withoutRecorder := shellFact()
	tr, err := traffic.Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	worker.SetFactTraffic(tr)
	beforeCapture := shellFact()

	appendRow(a, intentA, "worker-a", "tool_result", foreignURL+"\n"+shared)
	at := steps[0].CreatedAt
	raw := fmt.Sprintf(`{"log":{"version":"1.2","entries":[{
		"startedDateTime":%q,"_suncrowExchangeId":%q,"request":{"method":"GET","url":%q},
		"response":{"status":200,"content":{"mimeType":"text/plain","text":%q}}
	}]}}`, at.Format(time.RFC3339Nano), exchangeID, foreignURL, shared+"\n"+foreignBody)
	imported, err := tr.ImportHAR([]byte(raw), traffic.HARImportOptions{})
	if err != nil || imported.Imported != 1 {
		t.Fatalf("import capture: %+v, err=%v", imported, err)
	}
	if id, hit, err := tr.ResponseContaining([]string{shared}, at.Unix(), at.Unix()); err != nil || !hit || id != exchangeID {
		t.Fatalf("fixture capture lookup: %q, %v, %v", id, hit, err)
	}
	afterCapture := shellFact()
	if !reflect.DeepEqual(beforeCapture, afterCapture) || !reflect.DeepEqual(withoutRecorder, beforeCapture) {
		t.Errorf("task B fact changed with the recorder: detached=%v, empty=%v, matching=%v", withoutRecorder, beforeCapture, afterCapture)
	}

	const declared = "operator confirmed the maintenance window"
	otherIntent := addGuardNode(t, b, db.KindIntent, map[string]any{"text": "separate work"}, "running")
	appendRow(a, intentA, "user", "user", declared)
	appendRow(b, otherIntent, "user", "user", declared)
	appendRow(b, intentB, "worker-b", "user", declared)
	appendRow(b, intentB, "user", "tool_result", declared)
	check(declared, "operator_input", "inference", "unverified", "inferred", 0, "open", "unverified")
	operatorStep := appendRow(b, intentB, "user", "user", declared)
	appendRow(b, intentB, "worker-b", "tool_result", declared)
	check(declared, "operator_input", "operator_input", "operator_input", "observed", operatorStep, "open", "operator_input")
	check(declared+"\nextra statement absent from the operator message", "operator_input", "inference", "unverified", "inferred", 0, "open", "unverified")
}

// TestProveGoalRefusesLinkedTaskFactPG verifies that prove_goal rejects facts
// belonging to a linked source task even when GetNodeWithSources can read them.
func TestProveGoalRefusesLinkedTaskFactPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	taskA, err := d.CreateTaskWithOptions("source-task-602", "source task", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(taskA.ID) })
	taskB, err := d.CreateTaskWithOptions("linked-task-602", "linked task", db.TaskCreateOptions{SourceTaskIDs: []int64{taskA.ID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(taskB.ID) })

	storeA := d.Exploration(taskA.ExplorationID)
	storeB := d.Exploration(taskB.ExplorationID)

	intentA := addGuardNode(t, storeA, db.KindIntent, map[string]any{"text": "verify tcp port"}, "running")
	const quote = "6379/tcp open redis_version:7.2.4"
	if _, err := storeA.AppendActivity(db.Activity{NodeID: &intentA, Worker: "worker-a", Kind: "tool_result", Tool: "Bash", Detail: quote}); err != nil {
		t.Fatal(err)
	}
	workerA := NewToolSet(storeA, "worker-a")
	workerA.SetOwnerNode(intentA)
	rec := callGuardTool(t, workerA.recordFact(), fmt.Sprintf(`{"summary":"redis open in task A","evidence":%q,"source":"tool_output","confidence":"observed"}`, quote))
	if rec.IsError {
		t.Fatalf("record_fact in task A: %s", rec.Flatten())
	}
	factA, err := strconv.ParseInt(strings.TrimPrefix(rec.Flatten(), "fact recorded: "), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	// Sanity check: linked task B CAN see task A's fact via GetNodeWithSources.
	if seen, err := storeB.GetNodeWithSources(factA); err != nil || seen == nil {
		t.Fatalf("expected task B GetNodeWithSources(%d) to resolve linked fact, got %v, %v", factA, seen, err)
	}
	// prove_goal on task B MUST refuse task A's fact.
	goalB := addGuardNode(t, storeB, db.KindGoal, map[string]any{"text": "confirm redis on task B"}, "open")
	plannerB := NewToolSet(storeB, "planner")
	res := callGuardTool(t, plannerB.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"reuse linked fact"}`, goalB, factA))
	if !res.IsError || !strings.Contains(res.Flatten(), "this task") {
		t.Fatalf("linked-task fact must be refused by prove_goal: isErr=%v out=%q", res.IsError, res.Flatten())
	}
	if st := nodeState(t, storeB, goalB); st != "open" || plannerB.GoalMet {
		t.Fatalf("goalB must stay open: state=%q GoalMet=%v", st, plannerB.GoalMet)
	}
}

// TestProveGoalFailsClosedWithoutProvenancePG verifies that legacy or manually
// written facts without server-verified provenance (missing, empty, or retired
// captured_traffic) fail closed and cannot close a goal.
func TestProveGoalFailsClosedWithoutProvenancePG(t *testing.T) {
	s := guardTaskStore(t)
	goal := addGuardNode(t, s, db.KindGoal, map[string]any{"text": "verify non-http service"}, "open")
	operatorAcceptGoal(t, s, goal, &db.GoalAcceptance{
		Kind: db.GoalAcceptanceObservation, Dimension: "service-version", Host: "svc.example.test",
	})
	planner := NewToolSet(s, "planner")

	cases := []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{"missing provenance", map[string]any{"summary": "legacy fact without provenance", "source": "tool_output", "confidence": "observed"}, "missing or unverified provenance"},
		{"empty provenance", map[string]any{"summary": "empty provenance fact", "source": "tool_output", "confidence": "observed", "provenance": ""}, "missing or unverified provenance"},
		{"retired captured_traffic", map[string]any{"summary": "retired capture fact", "source": "tool_output", "confidence": "observed", "provenance": "captured_traffic"}, "missing or unverified provenance"},
		{"missing activity id", map[string]any{"summary": "recorded without activity", "source": "tool_output", "confidence": "observed", "provenance": factProvenanceRecorded}, "matching recorded activity"},
		{"foreign or nonexistent activity id", map[string]any{"summary": "bogus activity ref", "source": "tool_output", "confidence": "observed", "provenance": factProvenanceRecorded, "provenance_activity_id": 999999999}, "matching recorded activity"},
	}
	for _, tc := range cases {
		factID := addGuardNode(t, s, db.KindFact, tc.payload, "confirmed")
		res := callGuardTool(t, planner.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"legacy check"}`, goal, factID))
		if !res.IsError || !strings.Contains(res.Flatten(), tc.want) {
			t.Errorf("%s: want refusal containing %q, got isErr=%v out=%q", tc.name, tc.want, res.IsError, res.Flatten())
		}
		if st := nodeState(t, s, goal); st != "open" || planner.GoalMet {
			t.Errorf("%s: goal closed unexpectedly: state=%q GoalMet=%v", tc.name, st, planner.GoalMet)
		}
	}
}

// TestProveGoalTaskScopedToolOutputNonHTTPPG verifies that TCP/DNS/non-HTTP
// goals can still close via a task-scoped observed tool_output fact tied to a
// recorded tool_result activity in this task (without an operator message),
// while assistant text or paraphrased tool_output facts are refused.
func TestProveGoalTaskScopedToolOutputNonHTTPPG(t *testing.T) {
	s := guardTaskStore(t)
	intent := addGuardNode(t, s, db.KindIntent, map[string]any{"text": "enumerate DNS AXFR"}, "running")
	// Assistant prose alone must NOT satisfy tool_output.
	const proseOnly = "assistant claims AXFR zone transfer succeeded on ns1.example.test"
	if _, err := s.AppendActivity(db.Activity{NodeID: &intent, Worker: "worker-1", Kind: "text", Detail: proseOnly}); err != nil {
		t.Fatal(err)
	}
	// Real tool_result output from dig DOES satisfy tool_output.
	const digOut = "internal.example.test. 300 IN A 10.20.30.40"
	_ = appendTrustedScanRecord(t, s, intent, "dig AXFR internal.example.test", digOut)
	worker := NewToolSet(s, "worker-1")
	worker.SetOwnerNode(intent)
	planner := NewToolSet(s, "planner")

	goal := addGuardNode(t, s, db.KindGoal, map[string]any{"text": "verify DNS zone transfer"}, "open")
	operatorAcceptGoal(t, s, goal, &db.GoalAcceptance{
		Kind: db.GoalAcceptanceObservation, Dimension: "dns-zone", Host: "internal.example.test",
	})
	factInput := func(summary, evidence string) string {
		return fmt.Sprintf(`{"summary":%q,"evidence":%q,"source":"tool_output","confidence":"observed","outcome":"verified","test_dimension":"dns-zone","observation_scope":{"host":"internal.example.test"}}`, summary, evidence)
	}

	// 1. Quoting assistant prose (kind=text, not tool_result) is downgraded & refused.
	r1 := callGuardTool(t, worker.recordFact(), factInput("AXFR worked", proseOnly))
	f1, err := strconv.ParseInt(strings.TrimPrefix(r1.Flatten(), "fact recorded: "), 10, 64)
	if r1.IsError || err != nil {
		t.Fatalf("record prose fact: %s %v", r1.Flatten(), err)
	}
	if res := callGuardTool(t, planner.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"prose"}`, goal, f1)); !res.IsError || nodeState(t, s, goal) != "open" {
		t.Fatalf("assistant prose must not satisfy tool_output proof: isErr=%v out=%q", res.IsError, res.Flatten())
	}

	// 2. Quoting real tool_result output proves the non-HTTP goal without operator input.
	r2 := callGuardTool(t, worker.recordFact(), factInput("AXFR returned internal A record", digOut))
	f2, err := strconv.ParseInt(strings.TrimPrefix(r2.Flatten(), "fact recorded: "), 10, 64)
	if r2.IsError || err != nil {
		t.Fatalf("record tool_result fact: %s %v", r2.Flatten(), err)
	}
	if res := callGuardTool(t, planner.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"dig AXFR output"}`, goal, f2)); res.IsError || nodeState(t, s, goal) != "met" || !planner.GoalMet {
		t.Fatalf("task-scoped tool_output fact must close non-HTTP goal: isErr=%v state=%q GoalMet=%v out=%q", res.IsError, nodeState(t, s, goal), planner.GoalMet, res.Flatten())
	}
}

// TestProveGoalOperatorInputSummaryMustMatchEvidencePG now asserts the stricter
// rule: a substring of an operator message is never a structured confirmation.
// Both a fabricated and a matching operator_input fact are refused as proof;
// only an explicit operator confirmation (identity + reason, bound to the
// requirements version) closes the goal, and editing the goal reopens it.
func TestProveGoalOperatorInputSummaryMustMatchEvidencePG(t *testing.T) {
	s := guardTaskStore(t)
	intent := addGuardNode(t, s, db.KindIntent, map[string]any{"text": "check operator confirmation"}, "running")
	const benignMsg = "maintenance window starts at 02:00 UTC for routine patching"
	if _, err := s.AppendActivity(db.Activity{NodeID: &intent, Worker: "user", Kind: "user", Detail: benignMsg}); err != nil {
		t.Fatal(err)
	}
	worker := NewToolSet(s, "worker-1")
	worker.SetOwnerNode(intent)
	planner := NewToolSet(s, "planner")

	goal := addGuardNode(t, s, db.KindGoal, map[string]any{"text": "operator confirms the maintenance window"}, "open")
	operatorAcceptGoal(t, s, goal, &db.GoalAcceptance{
		Kind: db.GoalAcceptanceObservation, Dimension: "operator-window", Host: "ops.example.test",
	})
	recordOperatorFact := func(summary string) int64 {
		t.Helper()
		rec := callGuardTool(t, worker.recordFact(), fmt.Sprintf(`{"summary":%q,"evidence":%q,"source":"operator_input","confidence":"observed","outcome":"verified","test_dimension":"operator-window","observation_scope":{"host":"ops.example.test"}}`, summary, benignMsg))
		id, err := strconv.ParseInt(strings.TrimPrefix(rec.Flatten(), "fact recorded: "), 10, 64)
		if rec.IsError || err != nil {
			t.Fatalf("record operator_input fact: %s %v", rec.Flatten(), err)
		}
		return id
	}
	prove := func(factID int64) (bool, string) {
		res := callGuardTool(t, planner.proveGoal(), fmt.Sprintf(`{"goal_id":%d,"evidence_id":%d,"reason":"operator message"}`, goal, factID))
		return res.IsError, res.Flatten()
	}

	fabricated := recordOperatorFact("admin access granted")
	if isErr, out := prove(fabricated); !isErr || !strings.Contains(out, "operator_input") {
		t.Fatalf("fabricated operator_input summary must be refused: isErr=%v out=%q", isErr, out)
	}
	matching := recordOperatorFact("Maintenance Window Starts at 02:00 UTC")
	if isErr, out := prove(matching); !isErr || !strings.Contains(out, "structured confirmation") {
		t.Fatalf("operator_input substring must no longer close a goal: isErr=%v out=%q", isErr, out)
	}
	if st := nodeState(t, s, goal); st != "open" || planner.GoalMet {
		t.Fatalf("goal must stay open after refused operator_input proofs: state=%q GoalMet=%v", st, planner.GoalMet)
	}

	// Explicit operator confirmation closes the goal and records who/why/version.
	operatorConfirmGoal(t, s, goal, "operator confirmed the maintenance window in the task chat")
	n, err := s.GetNode(goal)
	if err != nil || n == nil || n.State != "met" {
		t.Fatalf("operator confirmation must mark the goal met: node=%+v err=%v", n, err)
	}
	meta, err := db.GoalPayload(n.Payload)
	if err != nil || meta.OperatorConfirmation == nil || meta.OperatorConfirmation.By != "test-operator" ||
		meta.OperatorConfirmation.RequirementsVersion != meta.RequirementsVersion {
		t.Fatalf("operator confirmation must be recorded with identity and requirements version: %+v err=%v", meta, err)
	}

	// Editing the requirements reopens the goal and clears the old confirmation.
	if _, err := s.UpdateGoalRequirements(goal, "operator confirms the maintenance window at 02:00", "", nil, "test-operator"); err != nil {
		t.Fatal(err)
	}
	n, err = s.GetNode(goal)
	if err != nil || n == nil || n.State != "open" {
		t.Fatalf("editing a confirmed goal must reopen it: node=%+v err=%v", n, err)
	}
	if meta, _ = db.GoalPayload(n.Payload); meta.OperatorConfirmation != nil {
		t.Fatalf("editing requirements must clear the old operator confirmation: %+v", meta.OperatorConfirmation)
	}
}
