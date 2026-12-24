package db

import (
	"context"
	"errors"
	"testing"
)

func TestGlobalFindingCaseRelationDrivenCreate(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "a")
	f2 := addCaseTestFinding(t, d, task.ID, "b")
	f3 := addCaseTestFinding(t, d, task.ID, "c")
	f4 := addCaseTestFinding(t, d, task.ID, "d")
	f5 := addCaseTestFinding(t, d, task.ID, "e")

	if _, err := d.CreateGlobalFindingCase("alice", "t", "", []int64{f1, f2}, nil); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("create without relations err=%v, want ErrFindingCaseInvalid", err)
	}
	if _, err := d.CreateGlobalFindingCase("alice", "t", "", []int64{f1, f2, f3}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	}); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("disconnected relations err=%v, want ErrFindingCaseInvalid", err)
	}
	if _, err := d.CreateGlobalFindingCase("alice", "t", "", []int64{f4, f5}, []FindingCaseRelationInput{
		{FindingA: f4, FindingB: f5, RelationKind: CaseRelationFingerprintDuplicate},
	}); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("manual fingerprint_duplicate edge err=%v, want ErrFindingCaseInvalid", err)
	}
	c, err := d.CreateGlobalFindingCase("alice", "t", "", []int64{f1, f2, f3}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
		{FindingA: f2, FindingB: f3, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatalf("create relation-driven case: %v", err)
	}
	if c.GroupKind != CaseGroupSameRootCause || len(c.Relations) != 2 || c.MemberCount != 3 {
		t.Fatalf("unexpected created case: group=%s relations=%d members=%d", c.GroupKind, len(c.Relations), c.MemberCount)
	}
	if c.TaskID != task.ID {
		t.Fatalf("origin task=%d, want %d", c.TaskID, task.ID)
	}
	// related_manual requires a rationale
	if _, err := d.CreateGlobalFindingCase("alice", "x", "", []int64{f4, f5}, []FindingCaseRelationInput{
		{FindingA: f4, FindingB: f5, RelationKind: CaseRelationRelatedManual},
	}); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("related_manual without rationale err=%v, want ErrFindingCaseInvalid", err)
	}
}

func TestGlobalFindingCaseSeverityConfirmStaleAndReset(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "sev1")
	f2 := addCaseTestFinding(t, d, task.ID, "sev2")
	if _, err := d.Exec(`UPDATE findings SET severity='medium' WHERE id = ANY($1::bigint[])`, []int64{f1, f2}); err != nil {
		t.Fatal(err)
	}
	c, err := d.CreateGlobalFindingCase("alice", "sev", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Severity != SeverityMedium || c.SeverityMode != SeverityModeDerivedMax || c.SeverityConfirmedStale {
		t.Fatalf("unexpected derived severity: %q mode=%q stale=%v", c.Severity, c.SeverityMode, c.SeverityConfirmedStale)
	}
	if _, err := d.ConfirmFindingCaseSeverity(c.ID, SeverityLow, "lower than derived", "alice"); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("confirm below derived err=%v, want ErrFindingCaseInvalid", err)
	}
	if _, err := d.ConfirmFindingCaseSeverity(c.ID, SeverityHigh, "", "alice"); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("confirm without rationale err=%v, want ErrFindingCaseInvalid", err)
	}
	confirmed, err := d.ConfirmFindingCaseSeverity(c.ID, SeverityHigh, "composite chain", "alice")
	if err != nil {
		t.Fatalf("confirm severity: %v", err)
	}
	if confirmed.SeverityMode != SeverityModeCombinedConfirmed || confirmed.Severity != SeverityHigh ||
		confirmed.SeverityConfirmedValue != SeverityHigh || confirmed.SeverityConfirmedStale {
		t.Fatalf("unexpected confirmed case: %+v", confirmed)
	}
	// A member escalating beyond the confirmed value makes the confirmation stale.
	if _, err := d.Exec(`UPDATE findings SET severity='critical' WHERE id=$1`, f1); err != nil {
		t.Fatal(err)
	}
	stale, err := d.RecomputeFindingCase(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Severity != SeverityCritical || !stale.SeverityConfirmedStale || stale.SeverityMode != SeverityModeCombinedConfirmed {
		t.Fatalf("expected stale confirmation with effective critical: severity=%q stale=%v mode=%q",
			stale.Severity, stale.SeverityConfirmedStale, stale.SeverityMode)
	}
	reset, err := d.ResetFindingCaseSeverity(c.ID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if reset.SeverityMode != SeverityModeDerivedMax || reset.Severity != SeverityCritical || reset.SeverityConfirmedStale {
		t.Fatalf("unexpected reset case: mode=%q severity=%q stale=%v", reset.SeverityMode, reset.Severity, reset.SeverityConfirmedStale)
	}
}

func TestGlobalFindingCaseDetachMiddleDissolvesAndBlocks(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "chain1")
	f2 := addCaseTestFinding(t, d, task.ID, "chain2")
	f3 := addCaseTestFinding(t, d, task.ID, "chain3")
	c, err := d.CreateGlobalFindingCase("alice", "chain", "", []int64{f1, f2, f3}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
		{FindingA: f2, FindingB: f3, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	detached, err := d.DetachFindingFromCaseGlobal(c.ID, f2, "independent root cause", "bob")
	if err != nil {
		t.Fatalf("detach middle: %v", err)
	}
	if detached.State != FindingCaseDissolved || len(detached.Members) != 0 {
		t.Fatalf("expected dissolved case after disconnecting detach: state=%s members=%d", detached.State, len(detached.Members))
	}
	if detached.Closure == nil || detached.Closure.RemovedFindingID == nil || *detached.Closure.RemovedFindingID != f2 {
		t.Fatalf("closure must be written before removal and keep the removed finding: %+v", detached.Closure)
	}
	blocks, err := blockedPairsTxFromDB(d, []int64{f1, f2, f3})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := blocks[[2]int64{min64(f1, f2), max64(f1, f2)}]; !ok {
		t.Fatalf("missing permanent blocker between %d and %d", f1, f2)
	}
	if _, ok := blocks[[2]int64{min64(f2, f3), max64(f2, f3)}]; !ok {
		t.Fatalf("missing permanent blocker between %d and %d", f2, f3)
	}
	// A blocked pair can never be re-created with a manual relation.
	_, f4 := addTwoFindings(t, d, task.ID, "blockcheck")
	_ = f4
	if _, err := d.CreateGlobalFindingCase("alice", "again", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	}); !errors.Is(err, ErrFindingCaseConflict) {
		t.Fatalf("re-creating blocked pair err=%v, want ErrFindingCaseConflict", err)
	}
}

func blockedPairsTxFromDB(d *DB, ids []int64) (map[[2]int64]string, error) {
	out := map[[2]int64]string{}
	rows, err := d.Query(`SELECT finding_a, finding_b, COALESCE(reason,'') FROM finding_case_blocks_global
WHERE finding_a = ANY($1::bigint[]) AND finding_b = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		var reason string
		if err := rows.Scan(&a, &b, &reason); err != nil {
			return nil, err
		}
		a, b = normalizePair(a, b)
		out[[2]int64{a, b}] = reason
	}
	return out, rows.Err()
}

func addTwoFindings(t *testing.T, d *DB, taskID int64, tag string) (int64, int64) {
	t.Helper()
	return addCaseTestFinding(t, d, taskID, tag+"-1"), addCaseTestFinding(t, d, taskID, tag+"-2")
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func TestGlobalFindingCaseMergeAndSplit(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "m1")
	f2 := addCaseTestFinding(t, d, task.ID, "m2")
	f3 := addCaseTestFinding(t, d, task.ID, "m3")
	f4 := addCaseTestFinding(t, d, task.ID, "m4")
	a, err := d.CreateGlobalFindingCase("alice", "A", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.CreateGlobalFindingCase("alice", "B", "", []int64{f3, f4}, []FindingCaseRelationInput{
		{FindingA: f3, FindingB: f4, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.MergeFindingCases(a.ID, b.ID, nil, "alice"); !errors.Is(err, ErrFindingCaseInvalid) {
		t.Fatalf("merge without a cross-issue relation err=%v, want ErrFindingCaseInvalid", err)
	}
	merged, err := d.MergeFindingCases(a.ID, b.ID, []FindingCaseRelationInput{
		{FindingA: f2, FindingB: f3, RelationKind: CaseRelationSameRootCause},
	}, "alice")
	if err != nil {
		t.Fatalf("merge cases: %v", err)
	}
	if len(merged.Members) != 4 {
		t.Fatalf("merged members=%d, want 4", len(merged.Members))
	}
	source, err := d.GetFindingCaseByID(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if source.State != FindingCaseDissolved || source.Closure == nil || source.Closure.MergedIntoCaseID == nil || *source.Closure.MergedIntoCaseID != a.ID {
		t.Fatalf("source closure must record merged_into_case_id: %+v", source.Closure)
	}
	split, err := d.SplitFindingCaseMembers(a.ID, []int64{f1, f2}, nil, "alice")
	if err != nil {
		t.Fatalf("split members: %v", err)
	}
	if len(split.Members) != 2 || split.SplitFromCaseID == nil || *split.SplitFromCaseID != a.ID {
		t.Fatalf("unexpected split case: members=%d split_from=%v", len(split.Members), split.SplitFromCaseID)
	}
	remainder, err := d.GetFindingCaseByID(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if remainder.State != FindingCaseActive || len(remainder.Members) != 2 {
		t.Fatalf("source should remain active with 2 members: state=%s members=%d", remainder.State, len(remainder.Members))
	}
}

func TestGlobalFindingCaseSuggestionLifecycle(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "s1")
	f2 := addCaseTestFinding(t, d, task.ID, "s2")
	c, err := d.CreateGlobalFindingCase("alice", "suggest", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	sg, err := d.CreateFindingCaseSuggestion("ai", SuggestionActionDetach, f1, nil, c.ID, "", "different sink", 0.9, nil, "", "", "", "", 0)
	if err != nil {
		t.Fatalf("create detach suggestion: %v", err)
	}
	if sg.State != SuggestionStatePending {
		t.Fatalf("suggestion state=%s, want pending", sg.State)
	}
	// The suggestion alone must not change membership.
	still, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(still.Members) != 2 || still.State != FindingCaseActive {
		t.Fatalf("pending suggestion must not change the case: members=%d state=%s", len(still.Members), still.State)
	}
	accepted, err := d.DecideFindingCaseSuggestion(sg.ID, true, "human", "confirmed")
	if err != nil {
		t.Fatalf("accept suggestion: %v", err)
	}
	if accepted.State != SuggestionStateAccepted || accepted.ResultCaseID == nil || *accepted.ResultCaseID != c.ID {
		t.Fatalf("unexpected accepted suggestion: %+v", accepted)
	}
	after, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != FindingCaseDissolved {
		t.Fatalf("accepting detach of a 2-member case must dissolve it: state=%s", after.State)
	}
	replay, err := d.DecideFindingCaseSuggestion(sg.ID, true, "human", "again")
	if err != nil || replay.State != SuggestionStateAccepted || replay.ResultCaseID == nil || *replay.ResultCaseID != c.ID {
		t.Fatalf("idempotent accept replay = %+v err=%v", replay, err)
	}
	// A new merge suggestion accepted by a human creates a new case.
	f3 := addCaseTestFinding(t, d, task.ID, "s3")
	f4 := addCaseTestFinding(t, d, task.ID, "s4")
	merge, err := d.CreateFindingCaseSuggestion("rule", SuggestionActionMerge, f3, []int64{f4}, 0, CaseRelationSameRootCause, "same handler", 0.8, nil, "", "", CaseGroupSameRootCause, "", 0)
	if err != nil {
		t.Fatalf("create merge suggestion: %v", err)
	}
	acceptedMerge, err := d.DecideFindingCaseSuggestion(merge.ID, true, "human", "")
	if err != nil || acceptedMerge.ResultCaseID == nil || *acceptedMerge.ResultCaseID <= 0 {
		t.Fatalf("accept merge suggestion = %+v err=%v", acceptedMerge, err)
	}
}

func TestGlobalFindingCaseReportVersionsAndRestore(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "r1")
	f2 := addCaseTestFinding(t, d, task.ID, "r2")
	c, err := d.CreateGlobalFindingCase("alice", "report", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.ReportVersion != 0 || (c.ReportStatus != ReportStatusNone && c.ReportStatus != ReportStatusQueued) {
		t.Fatalf("new case should start with no report version: version=%d status=%s", c.ReportVersion, c.ReportStatus)
	}
	v1, err := d.UpdateFindingCaseReportManual(c.ID, 0, "# report v1", "alice", "")
	if err != nil || v1.ReportVersion != 1 || v1.Report != "# report v1" || v1.ReportMode != ReportModeManual {
		t.Fatalf("manual report v1 = %+v err=%v", v1, err)
	}
	if _, err := d.UpdateFindingCaseReportManual(c.ID, 0, "# stale", "bob", ""); !errors.Is(err, ErrFindingCaseVersionConflict) {
		t.Fatalf("stale report edit err=%v, want ErrFindingCaseVersionConflict", err)
	}
	v2, err := d.UpdateFindingCaseReportManual(c.ID, 1, "# report v2", "alice", "second")
	if err != nil || v2.ReportVersion != 2 {
		t.Fatalf("manual report v2 = %+v err=%v", v2, err)
	}
	versions, err := d.ListFindingCaseReportVersions(c.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions=%d err=%v, want 2", len(versions), err)
	}
	restored, err := d.RestoreFindingCaseReportVersion(c.ID, 1, "bob")
	if err != nil || restored.ReportVersion != 3 || restored.Report != "# report v1" {
		t.Fatalf("restored = %+v err=%v", restored, err)
	}
	got, err := d.GetFindingCaseReportVersion(c.ID, 1, "")
	if err != nil || got.Report != "# report v1" {
		t.Fatalf("get version 1 = %+v err=%v", got, err)
	}
	if _, err := d.Exec(`UPDATE finding_case_report_versions SET report='tampered' WHERE case_id=$1 AND version=1`, c.ID); err == nil {
		t.Fatal("report versions must be immutable: UPDATE succeeded")
	}
}

func TestFindingCaseGlobalBackfillProjectsDuplicates(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1, err := d.AddFinding(task.ID, 0, "sqli", "dup canonical", SeverityHigh, "same summary", "GET https://dup.example/search?q=1", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	f2, err := d.AddFinding(task.ID, 0, "sqli", "dup canonical", SeverityHigh, "same summary", "GET https://dup.example/search?q=1", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	var dupOf int64
	if err := d.QueryRow(`SELECT COALESCE(duplicate_of,0) FROM findings WHERE id=$1`, f2).Scan(&dupOf); err != nil {
		t.Fatal(err)
	}
	if dupOf == 0 {
		t.Skip("fingerprint policy did not mark the second identical finding as a duplicate")
	}
	if _, err := d.Exec(`UPDATE finding_case_members SET case_id=case_id WHERE finding_id=$1`, f1); err != nil {
		t.Fatal(err)
	}
	// No case may exist yet for this canonical; rerun the idempotent backfill.
	if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, findingCaseBackfillSetting); err != nil {
		t.Fatal(err)
	}
	if err := d.repairFindingCaseGlobal(context.Background()); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	caseID, err := d.FindingCaseIDForFinding(dupOf)
	if err != nil {
		t.Fatal(err)
	}
	if caseID == 0 {
		t.Fatalf("backfill did not project duplicate %d into a dedup issue", f2)
	}
	c, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if c.GroupKind != CaseGroupDedup || c.MemberCount != 2 {
		t.Fatalf("dedup issue group=%s members=%d", c.GroupKind, c.MemberCount)
	}
	hasFP := false
	for _, r := range c.Relations {
		if r.RelationKind == CaseRelationFingerprintDuplicate {
			hasFP = true
		}
	}
	if !hasFP {
		t.Fatal("dedup issue must carry a fingerprint_duplicate relation")
	}
	// Re-running the backfill is a no-op.
	if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, findingCaseBackfillSetting); err != nil {
		t.Fatal(err)
	}
	if err := d.repairFindingCaseGlobal(context.Background()); err != nil {
		t.Fatalf("backfill rerun: %v", err)
	}
	again, err := d.FindingCaseIDForFinding(dupOf)
	if err != nil || again != caseID {
		t.Fatalf("backfill rerun changed membership: %d -> %d err=%v", caseID, again, err)
	}
}
