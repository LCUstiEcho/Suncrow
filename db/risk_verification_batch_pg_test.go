package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func addRiskVerificationBatchMatch(t *testing.T, d *DB, f riskTriageFixture, suffix string) int64 {
	t.Helper()
	store := d.RiskCalendar()
	cveID := fmt.Sprintf("CVE-2098-%s-%d", suffix, time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, cveID)
	})
	if err := store.UpsertRiskCVE(context.Background(), RiskCVEWrite{
		CVEID: cveID, Title: "Synthetic batched verification issue", Description: "test evidence",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.1,
		Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceRiskCVEMatches(context.Background(), cveID, "batch-v1", []RiskIntelMatch{{
		AssetRefID: f.refID, AssetID: f.assetID, CompanyID: f.companyID, Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	var matchID int64
	if err := d.QueryRow(`SELECT id FROM risk_intel_matches WHERE cve_id=$1 AND asset_ref_id=$2`,
		cveID, f.refID).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	return matchID
}

func TestRiskVerificationGroupedClaimsShareTask(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_verify_group"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	f := newRiskTriageFixture(t, d, "group")
	match2 := addRiskVerificationBatchMatch(t, d, f, "second")

	deadline := time.Now().UTC().Add(10 * time.Minute)
	req1, _, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: f.matchID, Mode: "detect_only", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	req2, _, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: match2, Mode: "detect_only", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimRiskVerificationRequestsByGroup(ctx, 4, 20)
	if err != nil || len(claimed) != 2 {
		t.Fatalf("grouped claim=%d err=%v, want 2 requests", len(claimed), err)
	}
	ids := []int64{claimed[0].ID, claimed[1].ID}
	task, err := d.CreateTaskWithOptions("batched risk verification", "verify two CVEs on one asset", TaskCreateOptions{
		TaskMode: TaskModeRiskVerify, CompanyIDs: []int64{f.companyID},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	taskID := task.ID
	attached, err := store.AttachTaskToRiskVerificationRequests(ctx, ids, taskID)
	if err != nil || attached != 2 {
		t.Fatalf("attached=%d err=%v, want 2", attached, err)
	}
	active, err := store.CountActiveRiskVerificationRequests(ctx)
	if err != nil || active != 1 {
		t.Fatalf("active grouped tasks=%d err=%v, want 1", active, err)
	}
	shared, err := store.ListRiskVerificationRequestsByTaskID(ctx, taskID)
	if err != nil || len(shared) != 2 {
		t.Fatalf("shared task requests=%d err=%v, want 2", len(shared), err)
	}

	match3 := addRiskVerificationBatchMatch(t, d, f, "third")
	req3, _, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: match3, Mode: "detect_only", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := store.ClaimRiskVerificationRequestsByGroup(ctx, 4, 20)
	if err != nil || len(blocked) != 0 {
		t.Fatalf("same-asset concurrent claim=%d err=%v, want 0", len(blocked), err)
	}

	if _, err := store.CancelRiskVerificationRequest(ctx, req1.ID, nil); err != nil {
		t.Fatal(err)
	}
	remaining, err := store.CountActiveRiskVerificationRequestsForTask(ctx, taskID)
	if err != nil || remaining != 1 {
		t.Fatalf("active after cancelling one request=%d err=%v, want 1", remaining, err)
	}
	shared, err = store.ListRiskVerificationRequestsByTaskID(ctx, taskID)
	if err != nil || len(shared) != 1 || shared[0].ID != req2.ID {
		t.Fatalf("shared task after one cancel=%+v err=%v", shared, err)
	}
	if _, err := store.CancelRiskVerificationRequest(ctx, req2.ID, nil); err != nil {
		t.Fatal(err)
	}
	remaining, err = store.CountActiveRiskVerificationRequestsForTask(ctx, taskID)
	if err != nil || remaining != 0 {
		t.Fatalf("active after cancelling all requests=%d err=%v, want 0", remaining, err)
	}

	claimed, err = store.ClaimRiskVerificationRequestsByGroup(ctx, 4, 20)
	if err != nil || len(claimed) != 1 || claimed[0].ID != req3.ID {
		t.Fatalf("claim after prior batch ended=%+v err=%v", claimed, err)
	}
	attached, err = store.AttachTaskToRiskVerificationRequests(ctx, []int64{req3.ID, req1.ID}, taskID)
	if err != nil || attached != 1 {
		t.Fatalf("partial attach=%d err=%v, want 1 active request", attached, err)
	}
}
