package db

import (
	"fmt"
	"testing"
	"time"
)

func TestFindingCaseRuleSuggestionsLifecycle(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	setFindingCaseRuleAutoAcceptForTest(t, d, false)
	if _, err := d.Exec(`DELETE FROM finding_case_suggestions WHERE source='rule'`); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("rule-suggest-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	refA := assetPlaneTestRef(t, d, scope.ID, "external", "test_ref", fmt.Sprintf("rule-a-%d", stamp), "Rule A")
	refB := assetPlaneTestRef(t, d, scope.ID, "external", "test_ref", fmt.Sprintf("rule-b-%d", stamp), "Rule B")

	task := newFindingCaseTask(t, d, TaskModeGoal)
	vuln := fmt.Sprintf("rule-test-%d", stamp)
	mk := func(evidence string) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, "rule candidate "+evidence, SeverityHigh, "s "+evidence, evidence, "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		return id
	}
	f1, f2 := mk("rule-e1-"+fmt.Sprint(stamp)), mk("rule-e2-"+fmt.Sprint(stamp))
	f3, f4 := mk("rule-e3-"+fmt.Sprint(stamp)), mk("rule-e4-"+fmt.Sprint(stamp))
	for _, pair := range [][2]int64{{f1, refA}, {f2, refA}, {f3, refB}, {f4, refB}} {
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}

	first, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatalf("rule pass: %v", err)
	}
	if first.Created == 0 {
		t.Fatalf("first rule pass reported no created suggestions")
	}
	suggestions, err := d.ListFindingCaseSuggestions("pending", 200)
	if err != nil {
		t.Fatal(err)
	}
	var sg *FindingCaseSuggestion
	for _, s := range suggestions {
		if s.Source != "rule" {
			continue
		}
		if (s.FindingID == f1 || s.FindingID == f2) && (len(s.OtherFindingIDs) == 1 && (s.OtherFindingIDs[0] == f1 || s.OtherFindingIDs[0] == f2)) {
			sg = s
			break
		}
	}
	if sg == nil {
		t.Fatalf("expected a rule suggestion for the same-asset pair, got %d pending", len(suggestions))
	}
	if sg.RelationKind != CaseRelationSameRootCause || sg.Action != SuggestionActionMerge {
		t.Fatalf("unexpected suggestion kind=%s action=%s", sg.RelationKind, sg.Action)
	}

	// Same digest again: no new row.
	before := len(suggestions)
	second, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if second.Created != 0 {
		t.Fatalf("second pass reported %d created suggestions for existing digests", second.Created)
	}
	suggestions, _ = d.ListFindingCaseSuggestions("pending", 200)
	if len(suggestions) != before {
		t.Fatalf("second pass added suggestions: %d -> %d", before, len(suggestions))
	}

	// Reject: the same input digest must not produce a new pending suggestion.
	if _, err := d.DecideFindingCaseSuggestion(sg.ID, false, "alice", "not the same root cause"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RunFindingCaseRuleSuggestions(50); err != nil {
		t.Fatal(err)
	}
	suggestions, _ = d.ListFindingCaseSuggestions("pending", 200)
	for _, s := range suggestions {
		if s.Source == "rule" && (s.FindingID == f1 || s.FindingID == f2) && (s.FindingID == sg.FindingID) {
			t.Fatalf("rejected rule suggestion re-raised: %+v", s)
		}
	}

	// Auto-accept: the other pair gets grouped automatically when enabled.
	if err := d.SetFindingCaseRuleAutoAccept(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetFindingCaseRuleAutoAccept(false) })
	// Start from the newest group so this pass is sure to reach f3/f4.
	resetFindingCaseRuleScanCursors(t, d)
	if _, err := d.RunFindingCaseRuleSuggestions(50); err != nil {
		t.Fatal(err)
	}
	got, err := d.FindingCaseIDForFinding(f3)
	if err != nil {
		t.Fatal(err)
	}
	if got == 0 {
		t.Fatalf("auto-accepted rule suggestion did not group f3")
	}
	if other, err := d.FindingCaseIDForFinding(f4); err != nil || other != got {
		t.Fatalf("auto-accepted rule suggestion did not group f4: case=%d err=%v", other, err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, got) })
	enabled, err := d.FindingCaseRuleAutoAccept()
	if err != nil || !enabled {
		t.Fatalf("auto accept setting not persisted: %v", err)
	}
}
