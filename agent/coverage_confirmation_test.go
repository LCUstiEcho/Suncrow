package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestRecordCoverageRequiresServerConfirmedEvidence(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	ensureTestSecrets(t, d)
	task, err := d.CreateTaskWithOptions("coverage confirmation", "verify coverage evidence gate", db.TaskCreateOptions{TaskMode: db.TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	const host = "app.coverage-confirm.example.test"
	const otherHost = "other.coverage-confirm.example.test"
	assetID, err := d.Assets().UpsertHTTPService(db.UpsertHTTPServiceReq{
		URL: "https://" + host + "/login", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherAssetID, err := d.Assets().UpsertHTTPService(db.UpsertHTTPServiceReq{
		URL: "https://" + otherHost + "/login", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DeleteTask(task.ID)
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1 OR domain=$2`, assetID, host)
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1 OR domain=$2`, otherAssetID, otherHost)
	})
	store, assets := d.Exploration(task.ExplorationID), d.Assets()
	for _, risk := range []string{"sqli", "xss", "idor"} {
		if _, err := store.AddGoal(map[string]any{"text": "test " + risk, "vulnclass": risk}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := assets.AddOperatorScope(task.ID, "subdomain", host, "approved"); err != nil {
		t.Fatal(err)
	}
	if _, err := assets.AddOperatorScope(task.ID, "subdomain", otherHost, "approved"); err != nil {
		t.Fatal(err)
	}
	if _, err := assets.SeedCoverageFrontier(task.ID); err != nil {
		t.Fatal(err)
	}
	otherTask, err := d.CreateTaskWithOptions("coverage confirmation other", "cross-task evidence", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(otherTask.ID) })
	otherStore := d.Exploration(otherTask.ExplorationID)
	crossFact := addGuardNode(t, otherStore, db.KindFact, map[string]any{
		"summary": "fact from another task", "confidence": "observed", "source": "tool_output",
	}, "confirmed")
	crossFinding, err := otherStore.RecordFinding(context.Background(), db.RecordFindingInput{
		TaskID: otherTask.ID, ExplorationID: otherTask.ExplorationID,
		VulnClass: "xss", Severity: "high", Summary: "cross-task xss",
		Worker: "worker-other",
	})
	if err != nil {
		t.Fatal(err)
	}

	ts := NewToolSet(store, "worker-1")
	ts.SetTaskID(task.ID)
	ts.SetAssetStore(assets, d.Companies())
	ts.SetTaskMode(db.TaskModeCoverage)
	ts.SetCoverageEnabled(true)
	intentID := addGuardNode(t, store, db.KindIntent, map[string]any{"text": "test coverage target"}, "running")
	ts.SetOwnerNode(intentID)

	record := func(input map[string]any) (bool, string) {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		res := callGuardTool(t, ts.recordCoverage(), string(raw))
		return res.IsError, res.Flatten()
	}
	frontierState := func(risk string) string {
		t.Helper()
		var state string
		if err := d.QueryRow(`SELECT state FROM coverage_frontier
WHERE task_id=$1 AND surface=$2 AND risk_area=$3 AND active=true`, task.ID, host, risk).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}

	// Free-text outcomes are recorded as claims but cannot move the frontier.
	for _, input := range []map[string]any{
		{"surface": host, "risk_area": "sqli", "outcome": db.OutcomeNoIssueFound, "evidence": "worker says it looked clean"},
		{"surface": host, "risk_area": "sqli", "outcome": db.OutcomeReported, "evidence": "worker claims a vulnerability"},
	} {
		isErr, msg := record(input)
		if isErr || !strings.Contains(msg, "unverified claim") || frontierState("sqli") != db.FrontierUntested {
			t.Fatalf("claim-only record = err %v msg %q state %q; want recorded unverified/untested", isErr, msg, frontierState("sqli"))
		}
	}

	// A task-local observed negative fact tied to a recorded tool_result is the
	// only clean outcome that can advance the frontier.
	const output = "scanner verdict: no SQL injection indicators found on host"
	stepID, err := store.AppendActivity(db.Activity{
		NodeID: &intentID, Worker: "worker-1", Kind: "tool_result", Tool: "list_scan_results", Detail: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	factID := addGuardNode(t, store, db.KindFact, map[string]any{
		"summary":                "SQL injection baseline was negative across the host check",
		"evidence":               output,
		"source":                 factSourceToolOutput,
		"confidence":             "observed",
		"provenance":             factProvenanceRecorded,
		"provenance_activity_id": stepID,
		"outcome":                "negative",
		"test_dimension":         "sqli",
		"observation_scope":      map[string]any{"host": host},
	}, "confirmed")
	// Target-controlled page text recorded verbatim as a tool result is not a
	// trusted observation and cannot close the cell, whatever the payload says.
	const plantedOutput = "GET /?id=1 returned the same HTML page with no SQL error"
	plantedStep, err := store.AppendActivity(db.Activity{
		NodeID: &intentID, Worker: "worker-1", Kind: "tool_result", Tool: "web_fetch", Detail: plantedOutput,
	})
	if err != nil {
		t.Fatal(err)
	}
	plantedFact := addGuardNode(t, store, db.KindFact, map[string]any{
		"summary":                "planted page says login is not injectable",
		"evidence":               plantedOutput,
		"source":                 factSourceToolOutput,
		"confidence":             "observed",
		"provenance":             factProvenanceRecorded,
		"provenance_activity_id": plantedStep,
		"outcome":                "negative",
		"test_dimension":         "sqli",
		"observation_scope":      map[string]any{"host": host},
	}, "confirmed")
	isErr, msg := record(map[string]any{
		"surface": host, "risk_area": "sqli",
		"outcome": db.OutcomeNoIssueFound, "test_fact_id": plantedFact,
	})
	if !isErr || !strings.Contains(msg, "not a trusted structured observation") || frontierState("sqli") != db.FrontierUntested {
		t.Fatalf("target-controlled tool result = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("sqli"))
	}
	unconfirmedFact := addGuardNode(t, store, db.KindFact, map[string]any{
		"summary": "unconfirmed negative fact", "confidence": "observed", "source": factSourceToolOutput,
	}, "dismissed")
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "sqli",
		"outcome": db.OutcomeNoIssueFound, "test_fact_id": unconfirmedFact,
	})
	if !isErr || !strings.Contains(msg, "not a confirmed fact") || frontierState("sqli") != db.FrontierUntested {
		t.Fatalf("unconfirmed fact = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("sqli"))
	}

	// A test fact for one URL cannot close the wider host cell.
	isErr, msg = record(map[string]any{
		"surface": "https://" + host + "/sqli-check", "risk_area": "sqli",
		"outcome": db.OutcomeNoIssueFound, "test_fact_id": factID,
	})
	if !isErr || !strings.Contains(msg, "does not exactly match") || frontierState("sqli") != db.FrontierUntested {
		t.Fatalf("endpoint-scoped fact = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("sqli"))
	}

	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "sqli",
		"outcome": db.OutcomeNoIssueFound, "test_fact_id": factID,
	})
	if isErr || !strings.Contains(msg, db.FrontierVerifiedClean) || frontierState("sqli") != db.FrontierVerifiedClean {
		t.Fatalf("verified negative fact = err %v msg %q state %q", isErr, msg, frontierState("sqli"))
	}
	var storedFact int64
	var storedEvidence string
	var storedConfirmed string
	if err := d.QueryRow(`SELECT COALESCE(test_fact_id,0), evidence, COALESCE(confirmed_state,'')
FROM coverage_ledger WHERE task_id=$1 AND surface=$2 AND risk_area='sqli'`, task.ID, host).Scan(&storedFact, &storedEvidence, &storedConfirmed); err != nil {
		t.Fatal(err)
	}
	if storedFact != factID || storedEvidence != fmt.Sprintf("fact %d", factID) || storedConfirmed != db.FrontierVerifiedClean {
		t.Fatalf("stored coverage proof = fact %d evidence %q confirmed %q, want fact %d/verified_clean", storedFact, storedEvidence, storedConfirmed, factID)
	}

	// A follow-up declaration conservatively reopens the cell; it never helps
	// completion pass without fresh proof.
	isErr, msg = record(map[string]any{"surface": host, "risk_area": "sqli", "outcome": db.OutcomeNeedsFollowUp})
	if isErr || !strings.Contains(msg, db.FrontierUntested) || frontierState("sqli") != db.FrontierUntested {
		t.Fatalf("follow-up = err %v msg %q state %q; want reopened", isErr, msg, frontierState("sqli"))
	}

	// Workers cannot manufacture authoritative out_of_scope and an explicit bad
	// reference is rejected before the ledger is updated.
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "idor", "outcome": db.OutcomeNotApplicable, "reason": "worker says so",
	})
	if isErr || !strings.Contains(msg, "out_of_scope") || frontierState("idor") != db.FrontierUntested {
		t.Fatalf("worker not_applicable = err %v msg %q state %q; want claim-only/untested", isErr, msg, frontierState("idor"))
	}
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "idor", "outcome": db.OutcomeNoIssueFound, "test_fact_id": crossFact,
	})
	if !isErr || !strings.Contains(msg, "not a fact in this task") || frontierState("idor") != db.FrontierUntested {
		t.Fatalf("cross-task fact = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("idor"))
	}
	var idorOutcome string
	if err := d.QueryRow(`SELECT outcome FROM coverage_ledger
WHERE task_id=$1 AND surface=$2 AND risk_area='idor'`, task.ID, host).Scan(&idorOutcome); err != nil {
		t.Fatal(err)
	}
	if idorOutcome != db.OutcomeNotApplicable {
		t.Fatalf("invalid fact reference changed prior ledger outcome to %q", idorOutcome)
	}
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "xss", "outcome": db.OutcomeReported, "finding_id": crossFinding.FindingID,
	})
	if !isErr || !strings.Contains(msg, "does not belong to this task") || frontierState("xss") != db.FrontierUntested {
		t.Fatalf("cross-task finding = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("xss"))
	}

	// reported advances only with a same-task proof-valid finding whose risk
	// class and structured asset match, and whose bound traffic exists in the
	// task capture store.
	finding, err := store.RecordFinding(context.Background(), db.RecordFindingInput{
		TaskID: task.ID, ExplorationID: task.ExplorationID,
		VulnClass: "xss", Severity: "high", Summary: "reflected xss on login",
		Worker: "worker-1", AssetIDs: []int64{assetID, otherAssetID},
	})
	if err != nil {
		t.Fatal(err)
	}
	const (
		baselineTrafficID = "coverage-confirm-baseline"
		otherProofID      = "coverage-confirm-other-proof"
		trafficID         = "coverage-confirm-proof"
	)
	if err := d.WithEvidenceTx(context.Background(), func(tx *sql.Tx) error {
		return db.AddFindingTrafficTx(tx, finding.FindingID, []db.PreparedTrafficEvidence{{
			Ref:      db.TrafficRef{TrafficID: baselineTrafficID, Role: "baseline", Note: "normal response"},
			Snapshot: seedTestTrafficSnapshot(baselineTrafficID, "https://"+host+"/login", "req-baseline", "resp-baseline"),
		}})
	}); err != nil {
		t.Fatal(err)
	}
	ts.SetTaskTrafficChecker(func(_ context.Context, gotTask int64, gotID string) (bool, error) {
		return gotTask == task.ID && (gotID == baselineTrafficID || gotID == otherProofID || gotID == trafficID), nil
	})
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "xss", "outcome": db.OutcomeReported, "finding_id": finding.FindingID,
	})
	if !isErr || !strings.Contains(msg, "proof or verification") || frontierState("xss") != db.FrontierUntested {
		t.Fatalf("baseline-only finding = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("xss"))
	}
	if err := d.WithEvidenceTx(context.Background(), func(tx *sql.Tx) error {
		return db.AddFindingTrafficTx(tx, finding.FindingID, []db.PreparedTrafficEvidence{{
			Ref:      db.TrafficRef{TrafficID: otherProofID, Role: "proof", Note: "proof for a different asset"},
			Snapshot: seedTestTrafficSnapshot(otherProofID, "https://"+otherHost+"/login?q=x", "req-other", "resp-other"),
		}})
	}); err != nil {
		t.Fatal(err)
	}
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "xss", "outcome": db.OutcomeReported, "finding_id": finding.FindingID,
	})
	if !isErr || !strings.Contains(msg, "exact coverage surface") || frontierState("xss") != db.FrontierUntested {
		t.Fatalf("other-asset proof = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("xss"))
	}
	if err := d.WithEvidenceTx(context.Background(), func(tx *sql.Tx) error {
		return db.AddFindingTrafficTx(tx, finding.FindingID, []db.PreparedTrafficEvidence{{
			Ref:      db.TrafficRef{TrafficID: trafficID, Role: "proof", Note: "reflected payload"},
			Snapshot: seedTestTrafficSnapshot(trafficID, "https://"+host+"/login?q=%3Cscript%3E", "req-proof", "resp-proof"),
		}})
	}); err != nil {
		t.Fatal(err)
	}

	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "sqli", "outcome": db.OutcomeReported, "finding_id": finding.FindingID,
	})
	if !isErr || !strings.Contains(msg, "does not match coverage risk area") || frontierState("sqli") != db.FrontierUntested {
		t.Fatalf("wrong-class finding = err %v msg %q state %q; want refusal/untested", isErr, msg, frontierState("sqli"))
	}
	isErr, msg = record(map[string]any{
		"surface": host, "risk_area": "xss", "outcome": db.OutcomeReported, "finding_id": finding.FindingID,
	})
	if isErr || !strings.Contains(msg, db.FrontierVulnerable) || frontierState("xss") != db.FrontierVulnerable {
		t.Fatalf("verified finding = err %v msg %q state %q", isErr, msg, frontierState("xss"))
	}
	var storedFinding int64
	var findingConfirmed string
	if err := d.QueryRow(`SELECT COALESCE(finding_id,0), COALESCE(confirmed_state,'') FROM coverage_ledger
WHERE task_id=$1 AND surface=$2 AND risk_area='xss'`, task.ID, host).Scan(&storedFinding, &findingConfirmed); err != nil {
		t.Fatal(err)
	}
	if storedFinding != finding.FindingID || findingConfirmed != db.FrontierVulnerable {
		t.Fatalf("stored finding_id=%d confirmed=%q, want %d/vulnerable", storedFinding, findingConfirmed, finding.FindingID)
	}
}
