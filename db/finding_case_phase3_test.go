package db

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func phase3IssueFixture(t *testing.T, d *DB, tag string) (int64, int64, *Task, int64) {
	t.Helper()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s-%d", tag, stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	refID := assetPlaneTestRef(t, d, scope.ID, "external", "test_ref", fmt.Sprintf("%s-%d", tag, stamp), tag)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	return companyID, scope.ID, task, refID
}

func drainFindingCaseRecomputeQueue(t *testing.T, d *DB) {
	t.Helper()
	for i := 0; i < 20; i++ {
		n, err := d.ConsumeFindingCaseRecomputeQueue(100)
		if err != nil {
			t.Fatalf("consume recompute queue: %v", err)
		}
		if n == 0 {
			return
		}
	}
	t.Fatalf("recompute queue did not drain")
}

func TestFindingCaseRetestChangesReportDigest(t *testing.T) {
	d := newFindingCaseTestDB(t)
	_, _, task, refID := phase3IssueFixture(t, d, "retest-digest")
	vuln := fmt.Sprintf("retest-digest-%d", time.Now().UnixNano())
	mk := func(tag string) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, "retest digest "+tag, SeverityHigh, "s "+tag, "e "+tag, "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f1, f2 := mk("a"), mk("b")
	c, err := d.CreateGlobalFindingCase("tester", "", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause, Rationale: "same vulnclass"},
	})
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, c.ID) })

	markReportClean := func() string {
		digest, err := d.FindingCaseCurrentDigest(c.ID)
		if err != nil {
			t.Fatalf("current digest: %v", err)
		}
		if _, err := d.Exec(`UPDATE finding_cases SET report='generated report', report_source_digest=$2,
report_dirty=false, report_status='ready', report_mode='auto' WHERE id=$1`, c.ID, digest); err != nil {
			t.Fatal(err)
		}
		return digest
	}

	var retestID int64
	if err := d.QueryRow(`INSERT INTO finding_retests(finding_id, status, verdict, summary, evidence, snapshot)
VALUES ($1,'completed','reproduced','first retest summary','evidence v1','{}'::jsonb) RETURNING id`, f1).Scan(&retestID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_retests WHERE id=$1`, retestID) })
	drainFindingCaseRecomputeQueue(t, d)
	got, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ReportDirty {
		t.Fatalf("retest create did not mark the parent report dirty")
	}
	var retestSummary string
	if err := d.QueryRow(`SELECT retest_summary::text FROM finding_cases WHERE id=$1`, c.ID).Scan(&retestSummary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(retestSummary, "completed") || !strings.Contains(retestSummary, "verdict_reproduced") {
		t.Fatalf("retest_summary did not aggregate the retest: %s", retestSummary)
	}

	cleanDigest := markReportClean()
	if _, err := d.Exec(`UPDATE finding_retests SET summary='second retest summary', evidence='evidence v2' WHERE id=$1`, retestID); err != nil {
		t.Fatal(err)
	}
	drainFindingCaseRecomputeQueue(t, d)
	got, err = d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ReportDirty {
		t.Fatalf("retest summary/evidence change did not invalidate the parent report digest")
	}
	if got.ReportSourceDigest != cleanDigest {
		t.Fatalf("stored digest should stay at the last generated value: got %q want %q", got.ReportSourceDigest, cleanDigest)
	}
	digestAfter, err := d.FindingCaseCurrentDigest(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if digestAfter == cleanDigest {
		t.Fatalf("current digest did not include retest content")
	}
}

func TestFindingCaseCompositeRuleSuggestion(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	setFindingCaseRuleAutoAcceptForTest(t, d, false)
	_, _, task, refID := phase3IssueFixture(t, d, "composite-rule")
	stamp := time.Now().UnixNano()
	mk := func(vuln, name string, sev string) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, name, sev, "summary "+name, "evidence "+name, "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	enabler := mk("information_disclosure", fmt.Sprintf("info leak %d", stamp), SeverityMedium)
	impact := mk("remote code execution", fmt.Sprintf("rce %d", stamp), SeverityMedium)

	if err := d.SetFindingCaseRuleAutoAccept(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetFindingCaseRuleAutoAccept(false) })
	res, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatalf("rule pass: %v", err)
	}
	if res.CompositeCandidates == 0 || res.CompositeCreated == 0 {
		t.Fatalf("expected composite candidates/created > 0, got %+v", res)
	}
	suggestions, err := d.ListFindingCaseSuggestions("pending", 200)
	if err != nil {
		t.Fatal(err)
	}
	var sg *FindingCaseSuggestion
	for _, s := range suggestions {
		if s.RelationKind != CaseRelationComposite {
			continue
		}
		ids := append([]int64{s.FindingID}, s.OtherFindingIDs...)
		hasEnabler, hasImpact := false, false
		for _, id := range ids {
			if id == enabler {
				hasEnabler = true
			}
			if id == impact {
				hasImpact = true
			}
		}
		if hasEnabler && hasImpact {
			sg = s
			break
		}
	}
	if sg == nil {
		t.Fatalf("composite suggestion for findings %d/%d not found", enabler, impact)
	}
	if sg.State != SuggestionStatePending {
		t.Fatalf("composite suggestion auto-resolved to %s", sg.State)
	}
	if sg.ProposedGroupKind != CaseGroupComposite || sg.ProposedSeverity != SeverityHigh {
		t.Fatalf("unexpected composite proposal group=%q severity=%q", sg.ProposedGroupKind, sg.ProposedSeverity)
	}
	var steps []map[string]any
	if err := json.Unmarshal(sg.Chain, &steps); err != nil || len(steps) < 2 {
		t.Fatalf("composite chain invalid: %s err=%v", string(sg.Chain), err)
	}
	if steps[0]["role"] != "enabler" || steps[len(steps)-1]["role"] != "impact" {
		t.Fatalf("composite chain order unexpected: %s", string(sg.Chain))
	}

	decided, err := d.DecideFindingCaseSuggestion(sg.ID, true, "tester", "confirmed chain")
	if err != nil {
		t.Fatalf("accept composite suggestion: %v", err)
	}
	if decided.State != SuggestionStateAccepted || decided.ResultCaseID == nil {
		t.Fatalf("composite suggestion not accepted: %+v", decided)
	}
	caseID := *decided.ResultCaseID
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, caseID) })
	cs, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if cs.GroupKind != CaseGroupComposite || cs.SeverityMode != SeverityModeCombinedConfirmed {
		t.Fatalf("accepted composite case group=%q severity_mode=%q", cs.GroupKind, cs.SeverityMode)
	}
	if cs.Severity != SeverityHigh || cs.SeverityConfirmedValue != SeverityHigh {
		t.Fatalf("accepted composite severity=%q confirmed=%q", cs.Severity, cs.SeverityConfirmedValue)
	}
	if cs.SeverityConfirmedBy != "tester" || strings.TrimSpace(cs.SeverityRationale) == "" {
		t.Fatalf("accepted composite confirmation actor=%q rationale=%q", cs.SeverityConfirmedBy, cs.SeverityRationale)
	}
}

func TestFindingCaseReconcileRepairsCacheDrift(t *testing.T) {
	d := newFindingCaseTestDB(t)
	_, _, task, refID := phase3IssueFixture(t, d, "reconcile")
	vuln := fmt.Sprintf("reconcile-%d", time.Now().UnixNano())
	mk := func(tag string) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, "reconcile "+tag, SeverityHigh, "s "+tag, "e "+tag, "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f1, f2 := mk("a"), mk("b")
	c, err := d.CreateGlobalFindingCase("tester", "", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause, Rationale: "same"},
	})
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, c.ID) })

	if _, err := d.Exec(`UPDATE finding_cases SET member_count=999, effective_member_count=999, severity='low' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSetting(findingCaseReconcileCursorSettingKey, "0"); err != nil {
		t.Fatal(err)
	}
	res, err := d.ReconcileFindingCases(2000)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Checked == 0 || res.Repaired == 0 || res.CacheDrift == 0 {
		t.Fatalf("reconcile did not report the manufactured drift: %+v", res)
	}
	got, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MemberCount != 2 || got.EffectiveMemberCount != 2 || got.Severity != SeverityHigh {
		t.Fatalf("cache not repaired: members=%d effective=%d severity=%q", got.MemberCount, got.EffectiveMemberCount, got.Severity)
	}
	repairs, err := d.ListFindingCaseReconcileRepairs(200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range repairs {
		if r.CaseID == c.ID && r.Kind == "cache_drift" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("cache_drift repair for case %d not logged", c.ID)
	}
	last, err := d.LastFindingCaseReconcile()
	if err != nil || last == nil || last.Checked == 0 {
		t.Fatalf("last reconcile summary missing: %+v err=%v", last, err)
	}
}
