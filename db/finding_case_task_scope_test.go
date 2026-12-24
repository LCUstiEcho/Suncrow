package db

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func countSuggestionRowsForFinding(t *testing.T, d *DB, findingID int64) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_case_suggestions WHERE finding_id=$1`, findingID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFindingCaseTriageListsAndReviewsSourceTaskCases(t *testing.T) {
	d := newFindingCaseTestDB(t)
	source := newFindingCaseTask(t, d, TaskModeGoal)
	unrelated := newFindingCaseTask(t, d, TaskModeGoal)
	triage := newFindingCaseTask(t, d, TaskModeTriage, source.ID)

	s1 := addCaseTestFinding(t, d, source.ID, "triage-src-one")
	s2 := addCaseTestFinding(t, d, source.ID, "triage-src-two")
	u1 := addCaseTestFinding(t, d, unrelated.ID, "triage-unrelated-one")
	u2 := addCaseTestFinding(t, d, unrelated.ID, "triage-unrelated-two")

	srcCase, err := d.CreateFindingCase(source.ID, "source case", "", "", "alice", []int64{s1, s2})
	if err != nil {
		t.Fatalf("create source case: %v", err)
	}
	otherCase, err := d.CreateFindingCase(unrelated.ID, "unrelated case", "", "", "alice", []int64{u1, u2})
	if err != nil {
		t.Fatalf("create unrelated case: %v", err)
	}

	listed, err := d.ListFindingCases(triage.ID, 50)
	if err != nil {
		t.Fatalf("list triage cases: %v", err)
	}
	seen := map[int64]bool{}
	for _, c := range listed {
		seen[c.ID] = true
	}
	if !seen[srcCase.ID] {
		t.Fatalf("triage list missing directly related source-task case %d: %+v", srcCase.ID, listed)
	}
	if seen[otherCase.ID] {
		t.Fatalf("triage list leaked unrelated case %d", otherCase.ID)
	}

	if _, err := d.GetFindingCase(triage.ID, srcCase.ID); err != nil {
		t.Fatalf("triage get source-task case: %v", err)
	}
	if _, err := d.GetFindingCase(triage.ID, otherCase.ID); !errors.Is(err, ErrFindingCaseNotFound) {
		t.Fatalf("triage get unrelated case err=%v, want ErrFindingCaseNotFound", err)
	}
	if _, err := d.RecordFindingCaseReview(triage.ID, srcCase.ID, s1, FindingCaseDecisionMerged,
		"same unsafe query builder", "same sink reached from both findings", "triage"); err != nil {
		t.Fatalf("triage review source-task case: %v", err)
	}

	// The same list must stay scoped for a non-triage task.
	sourceListed, err := d.ListFindingCases(source.ID, 50)
	if err != nil {
		t.Fatalf("list source cases: %v", err)
	}
	for _, c := range sourceListed {
		if c.ID == otherCase.ID {
			t.Fatalf("source task list leaked unrelated case %d", otherCase.ID)
		}
	}
}

func TestFindingCaseSuggestionCallerTaskScopeForTriage(t *testing.T) {
	d := newFindingCaseTestDB(t)
	source := newFindingCaseTask(t, d, TaskModeGoal)
	unrelated := newFindingCaseTask(t, d, TaskModeGoal)
	triage := newFindingCaseTask(t, d, TaskModeTriage, source.ID)

	s1 := addCaseTestFinding(t, d, source.ID, "triage-sg-src-one")
	s2 := addCaseTestFinding(t, d, source.ID, "triage-sg-src-two")
	s3 := addCaseTestFinding(t, d, source.ID, "triage-sg-src-three")
	s4 := addCaseTestFinding(t, d, source.ID, "triage-sg-src-four")
	u1 := addCaseTestFinding(t, d, unrelated.ID, "triage-sg-unrelated-one")
	u2 := addCaseTestFinding(t, d, unrelated.ID, "triage-sg-unrelated-two")

	srcCase, err := d.CreateFindingCase(source.ID, "triage source case", "", "", "alice", []int64{s1, s2})
	if err != nil {
		t.Fatalf("create source case: %v", err)
	}
	otherCase, err := d.CreateFindingCase(unrelated.ID, "triage unrelated case", "", "", "alice", []int64{u1, u2})
	if err != nil {
		t.Fatalf("create unrelated case: %v", err)
	}

	// Triage may suggest a new group over directly related source findings and
	// may target a case visible through the same scope.
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, s3, []int64{s4}, 0,
		CaseRelationSameRootCause, "same handler", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID); err != nil {
		t.Fatalf("triage suggestion over source findings: %v", err)
	}
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, s3, []int64{s1}, srcCase.ID,
		CaseRelationSameRootCause, "same handler", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID); err != nil {
		t.Fatalf("triage suggestion targeting source case: %v", err)
	}

	before := countSuggestionRowsForFinding(t, d, u1)
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, s3, []int64{u1}, 0,
		CaseRelationSameRootCause, "cross task", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID); !errors.Is(err, ErrFindingNotFound) {
		t.Fatalf("triage suggestion with unrelated finding err=%v, want ErrFindingNotFound", err)
	}
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, u1, []int64{u2}, 0,
		CaseRelationSameRootCause, "cross task", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID); !errors.Is(err, ErrFindingNotFound) {
		t.Fatalf("triage suggestion wholly in unrelated task err=%v, want ErrFindingNotFound", err)
	}
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, s3, []int64{s4}, otherCase.ID,
		CaseRelationSameRootCause, "cross task target", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID); !errors.Is(err, ErrFindingCaseNotFound) {
		t.Fatalf("triage suggestion targeting unrelated case err=%v, want ErrFindingCaseNotFound", err)
	}
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionDetach, u1, nil, otherCase.ID,
		"", "different sink", 0.8, nil, "", "", "", "", triage.ID); !errors.Is(err, ErrFindingNotFound) {
		t.Fatalf("triage detach suggestion on unrelated finding err=%v, want ErrFindingNotFound", err)
	}
	if after := countSuggestionRowsForFinding(t, d, u1); after != before {
		t.Fatalf("rejected suggestions inserted rows for finding %d: before=%d after=%d", u1, before, after)
	}

	// Out-of-scope and nonexistent ids must be indistinguishable.
	_, errOut := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, u1, []int64{s3}, 0,
		CaseRelationSameRootCause, "cross task", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID)
	_, errMissing := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, 999999999, []int64{s3}, 0,
		CaseRelationSameRootCause, "cross task", 0.8, nil, "", "", CaseGroupSameRootCause, "", triage.ID)
	if errOut == nil || errMissing == nil {
		t.Fatalf("expected not-found errors, got out=%v missing=%v", errOut, errMissing)
	}
	wantMissing := strings.ReplaceAll(errMissing.Error(), "999999999", strconv.FormatInt(u1, 10))
	if errOut.Error() != wantMissing {
		t.Fatalf("out-of-scope error %q differs from missing-id error %q", errOut.Error(), wantMissing)
	}
}

func TestFindingCaseSuggestionCallerTaskScopeForGoalTask(t *testing.T) {
	d := newFindingCaseTestDB(t)
	owner := newFindingCaseTask(t, d, TaskModeGoal)
	other := newFindingCaseTask(t, d, TaskModeGoal)

	a1 := addCaseTestFinding(t, d, owner.ID, "goal-own-one")
	a2 := addCaseTestFinding(t, d, owner.ID, "goal-own-two")
	b1 := addCaseTestFinding(t, d, other.ID, "goal-other-one")
	b2 := addCaseTestFinding(t, d, other.ID, "goal-other-two")
	b3 := addCaseTestFinding(t, d, other.ID, "goal-other-three")

	otherCase, err := d.CreateFindingCase(other.ID, "goal other case", "", "", "alice", []int64{b1, b2})
	if err != nil {
		t.Fatalf("create other case: %v", err)
	}

	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, a1, []int64{a2}, 0,
		CaseRelationSameRootCause, "same handler", 0.8, nil, "", "", CaseGroupSameRootCause, "", owner.ID); err != nil {
		t.Fatalf("goal task suggestion over own findings: %v", err)
	}
	before := countSuggestionRowsForFinding(t, d, b1)
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, a1, []int64{b1}, 0,
		CaseRelationSameRootCause, "cross task", 0.8, nil, "", "", CaseGroupSameRootCause, "", owner.ID); !errors.Is(err, ErrFindingNotFound) {
		t.Fatalf("goal task cross-task finding err=%v, want ErrFindingNotFound", err)
	}
	if _, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionMerge, a1, []int64{a2}, otherCase.ID,
		CaseRelationSameRootCause, "cross task target", 0.8, nil, "", "", CaseGroupSameRootCause, "", owner.ID); !errors.Is(err, ErrFindingCaseNotFound) {
		t.Fatalf("goal task cross-task target case err=%v, want ErrFindingCaseNotFound", err)
	}
	if after := countSuggestionRowsForFinding(t, d, b1); after != before {
		t.Fatalf("rejected suggestions inserted rows for finding %d: before=%d after=%d", b1, before, after)
	}

	// Unrestricted system/operator callers (rule scans, archive restore) keep
	// the ability to propose suggestions across tasks.
	if _, err := d.CreateFindingCaseSuggestion("rule", SuggestionActionMerge, a1, []int64{b3}, 0,
		CaseRelationSameRootCause, "global scan", 0.6, nil, "", "", CaseGroupSameRootCause, "", 0); err != nil {
		t.Fatalf("unrestricted caller suggestion: %v", err)
	}
}
