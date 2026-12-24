package db

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func suggestionIdentityFixture(t *testing.T, d *DB, tag string) (*Task, int64, func(vuln, name, severity string) int64) {
	t.Helper()
	_, _, task, refID := phase3IssueFixture(t, d, tag)
	stamp := time.Now().UnixNano()
	mk := func(vuln, name, severity string) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, fmt.Sprintf("%s %d", name, stamp), severity, "summary", "evidence", "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	return task, refID, mk
}

func suggestionsForFinding(t *testing.T, d *DB, findingID int64) []*FindingCaseSuggestion {
	t.Helper()
	all, err := d.ListFindingCaseSuggestions("", 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []*FindingCaseSuggestion
	for _, s := range all {
		if s.FindingID == findingID {
			out = append(out, s)
		}
	}
	return out
}

func TestRuleAutoAcceptNeverAcceptsPendingAISuggestion(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	_, _, mk := suggestionIdentityFixture(t, d, "auto-ai")
	vuln := fmt.Sprintf("auto-ai-%d", time.Now().UnixNano())
	f1, f2 := mk(vuln, "first", SeverityMedium), mk(vuln, "second", SeverityMedium)
	ai, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, f1, []int64{f2}, 0,
		CaseRelationSameRootCause, "AI sees the same root cause", 0.9, nil, "model", "v1", CaseGroupSameRootCause, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetFindingCaseRuleAutoAccept(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetFindingCaseRuleAutoAccept(false) })
	res, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created == 0 {
		t.Fatalf("rule pass created no suggestion: %+v", res)
	}
	var aiRow, ruleRow *FindingCaseSuggestion
	for _, s := range suggestionsForFinding(t, d, f1) {
		if s.ID == ai.ID {
			aiRow = s
		}
		if s.Source == "rule" && s.RelationKind == CaseRelationSameRootCause {
			ruleRow = s
		}
	}
	if aiRow == nil || aiRow.State != SuggestionStatePending {
		t.Fatalf("pending AI suggestion was changed: %+v", aiRow)
	}
	if ruleRow == nil || ruleRow.State != SuggestionStateAccepted || ruleRow.DecidedBy != "rule-auto" {
		t.Fatalf("rule suggestion was not auto-accepted separately: %+v", ruleRow)
	}
}

func TestRejectedAISuggestionDoesNotBlockRuleSuggestion(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	_, _, mk := suggestionIdentityFixture(t, d, "rejected-ai")
	vuln := fmt.Sprintf("rejected-ai-%d", time.Now().UnixNano())
	f1, f2 := mk(vuln, "first", SeverityMedium), mk(vuln, "second", SeverityMedium)
	ai, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, f1, []int64{f2}, 0,
		CaseRelationSameRootCause, "AI proposal", 0.8, nil, "model", "v1", CaseGroupSameRootCause, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecideFindingCaseSuggestion(ai.ID, false, "tester", "not the same root"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetFindingCaseRuleAutoAccept(false); err != nil {
		t.Fatal(err)
	}
	res, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created == 0 {
		t.Fatalf("rejected AI row blocked the rule candidate: %+v", res)
	}
	var ruleRow *FindingCaseSuggestion
	for _, s := range suggestionsForFinding(t, d, f1) {
		if s.Source == "rule" && s.RelationKind == CaseRelationSameRootCause {
			ruleRow = s
		}
	}
	if ruleRow == nil || ruleRow.State != SuggestionStatePending {
		t.Fatalf("rule suggestion missing or not pending: %+v", ruleRow)
	}
}

func TestSuggestionDedupIdentityIncludesSourceAndProposalSemantics(t *testing.T) {
	d := newFindingCaseTestDB(t)
	_, _, mk := suggestionIdentityFixture(t, d, "identity")
	f1 := mk("class-a", "first", SeverityMedium)
	f2 := mk("class-b", "second", SeverityMedium)
	create := func(source, relation, group, severity, rationale string) *FindingCaseSuggestion {
		s, err := d.CreateFindingCaseSuggestion(source, SuggestionActionMerge, f1, []int64{f2}, 0,
			relation, rationale, 0.7, nil, "model", "v1", group, severity, 0)
		if err != nil {
			t.Fatalf("create %s/%s/%s/%s: %v", source, relation, group, severity, err)
		}
		return s
	}
	aiSameRoot := create("ai", CaseRelationSameRootCause, CaseGroupSameRootCause, "", "same root")
	aiCompositeHigh := create("ai", CaseRelationComposite, CaseGroupComposite, SeverityHigh, "composite chain")
	aiCompositeHighAgain := create("ai", CaseRelationComposite, CaseGroupComposite, SeverityHigh, "composite chain")
	if aiCompositeHighAgain.ID != aiCompositeHigh.ID {
		t.Fatalf("identical proposal was not deduped: %d != %d", aiCompositeHighAgain.ID, aiCompositeHigh.ID)
	}
	aiCompositeCritical := create("ai", CaseRelationComposite, CaseGroupComposite, SeverityCritical, "composite chain")
	ruleSameRoot := create("rule", CaseRelationSameRootCause, CaseGroupSameRootCause, "", "same root")
	ids := map[int64]bool{}
	for _, s := range []*FindingCaseSuggestion{aiSameRoot, aiCompositeHigh, aiCompositeCritical, ruleSameRoot} {
		ids[s.ID] = true
	}
	if len(ids) != 4 {
		t.Fatalf("semantically different proposals collapsed into %d rows: %v", len(ids), ids)
	}
}

func TestCompositeSuggestionSeverityIsNeverSilentlyConfirmed(t *testing.T) {
	d := newFindingCaseTestDB(t)
	_, _, mk := suggestionIdentityFixture(t, d, "composite-severity")

	// Empty proposal: accept merges, but leaves the case on derived_max.
	f1 := mk("enabler-a", "enabler", SeverityMedium)
	f2 := mk("impact-a", "impact", SeverityMedium)
	empty, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, f1, []int64{f2}, 0,
		CaseRelationComposite, "chain shown", 0.8, nil, "model", "v1", CaseGroupComposite, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decided, err := d.DecideFindingCaseSuggestion(empty.ID, true, "tester", "accept merge")
	if err != nil || decided.ResultCaseID == nil {
		t.Fatalf("accept empty-proposal composite: %+v err=%v", decided, err)
	}
	caseID := *decided.ResultCaseID
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, caseID) })
	cs, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if cs.SeverityMode != SeverityModeDerivedMax || cs.Severity != SeverityMedium {
		t.Fatalf("empty proposal must not confirm severity: mode=%q severity=%q confirmed=%q", cs.SeverityMode, cs.Severity, cs.SeverityConfirmedValue)
	}

	// A proposal below the current derived maximum is rejected at creation.
	f3 := mk("enabler-b", "enabler", SeverityHigh)
	f4 := mk("impact-b", "impact", SeverityHigh)
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, f3, []int64{f4}, 0,
		CaseRelationComposite, "chain shown", 0.8, nil, "model", "v1", CaseGroupComposite, SeverityLow, 0); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("low proposal error = %v, want ErrFindingCaseInvalid", err)
	}

	// A proposal that was valid at creation must be re-checked at acceptance:
	// a member upgraded to critical in between wins; no confirmation is written.
	f5 := mk("enabler-c", "enabler", SeverityMedium)
	f6 := mk("impact-c", "impact", SeverityMedium)
	sg, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, f5, []int64{f6}, 0,
		CaseRelationComposite, "chain shown", 0.8, nil, "model", "v1", CaseGroupComposite, SeverityHigh, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ChangeFindingSeverity(t.Context(), FindingSeverityChange{FindingID: f5, Severity: SeverityCritical, ExpectedSeverity: SeverityMedium, ActorType: "system", ActorID: "test"}); err != nil {
		t.Fatal(err)
	}
	decided2, err := d.DecideFindingCaseSuggestion(sg.ID, true, "tester", "accept merge")
	if err != nil || decided2.ResultCaseID == nil {
		t.Fatalf("accept stale-proposal composite: %+v err=%v", decided2, err)
	}
	caseID2 := *decided2.ResultCaseID
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, caseID2) })
	cs2, err := d.GetFindingCaseByID(caseID2)
	if err != nil {
		t.Fatal(err)
	}
	if cs2.SeverityMode != SeverityModeDerivedMax || cs2.Severity != SeverityCritical {
		t.Fatalf("stale proposal confirmed severity: mode=%q severity=%q confirmed=%q", cs2.SeverityMode, cs2.Severity, cs2.SeverityConfirmedValue)
	}
	if decided2.DecisionReason == "" {
		t.Fatal("skipped confirmation must explain why in the decision reason")
	}
}
