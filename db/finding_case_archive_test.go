package db

import (
	"context"
	"encoding/json"
	"testing"
)

func archiveIssueTestTask(t *testing.T, d *DB) (int64, int64, int64) {
	t.Helper()
	task := newFindingCaseTask(t, d, TaskModeGoal)
	evidence := "GET https://archive-issue.example/search?q=1"
	f1, err := d.AddFinding(task.ID, 0, "sqli", "archive canonical", SeverityHigh, "same", evidence, "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	f2, err := d.AddFinding(task.ID, 0, "sqli", "archive canonical", SeverityHigh, "same", evidence, "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	caseID, err := d.FindingCaseIDForFinding(f1)
	if err != nil || caseID == 0 {
		t.Fatalf("ingest did not project the duplicate into a dedup issue: case=%d err=%v", caseID, err)
	}
	if err := d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	return task.ID, f1, f2
}

func archiveIssueSnapshot(t *testing.T, d *DB, taskID int64) (int64, *TaskArchiveSnapshot) {
	t.Helper()
	archive, err := d.QueueTaskArchive(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimTaskArchiveJob(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.SnapshotTaskArchive(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.FormatVersion != TaskArchiveFormatVersion || TaskArchiveFormatVersion != 4 {
		t.Fatalf("archive format = %d", snapshot.FormatVersion)
	}
	if len(snapshot.IssueSidecar) == 0 {
		t.Fatal("format 4 archive must carry the issue sidecar")
	}
	var sidecar archiveFindingCaseSidecar
	if err := json.Unmarshal(snapshot.IssueSidecar, &sidecar); err != nil {
		t.Fatal(err)
	}
	if len(sidecar.Cases) != 1 || len(sidecar.Cases[0].ArchivedIDs) != 2 {
		t.Fatalf("unexpected sidecar: %+v", sidecar)
	}
	if err := d.CompleteTaskArchive(archive.ID, snapshot, "/tmp/issue-sidecar-test.tar.zst", "fixture", 1, 1); err != nil {
		t.Fatal(err)
	}
	return archive.ID, snapshot
}

func archiveIssueRestore(t *testing.T, d *DB, archiveID int64, snapshot *TaskArchiveSnapshot) {
	t.Helper()
	if _, err := d.QueueTaskArchiveRestore(archiveID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimTaskArchiveJob(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RestoreTaskArchive(archiveID, snapshot, 0); err != nil {
		t.Fatal(err)
	}
}

func TestFindingCaseArchiveSidecarRebuildsIdentityAndReattaches(t *testing.T) {
	d := newFindingCaseTestDB(t)
	taskID, f1, f2 := archiveIssueTestTask(t, d)
	caseID, err := d.FindingCaseIDForFinding(f1)
	if err != nil {
		t.Fatal(err)
	}
	archiveID, snapshot := archiveIssueSnapshot(t, d, taskID)

	// The archive physically removed the members but the recompute worker has
	// not run yet: the issue row is still active with no members.
	archiveIssueRestore(t, d, archiveID, snapshot)

	if got, err := d.FindingCaseIDForFinding(f1); err != nil || got != caseID {
		t.Fatalf("restored canonical not re-attached: got=%d want=%d err=%v", got, caseID, err)
	}
	if got, err := d.FindingCaseIDForFinding(f2); err != nil || got != caseID {
		t.Fatalf("restored duplicate not re-attached: got=%d want=%d err=%v", got, caseID, err)
	}
	var dupOf int64
	if err := d.QueryRow(`SELECT COALESCE(duplicate_of,0) FROM findings WHERE id=$1`, f2).Scan(&dupOf); err != nil {
		t.Fatal(err)
	}
	if dupOf != f1 {
		t.Fatalf("restored duplicate_of = %d, want %d", dupOf, f1)
	}
	if _, err := d.ConsumeFindingCaseRecomputeQueue(50); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != FindingCaseActive || len(got.Members) != 2 {
		t.Fatalf("issue after restore reconcile: state=%s members=%d", got.State, len(got.Members))
	}
}

func TestFindingCaseArchiveSidecarDoesNotResurrectDissolvedIssue(t *testing.T) {
	d := newFindingCaseTestDB(t)
	taskID, f1, f2 := archiveIssueTestTask(t, d)
	caseID, err := d.FindingCaseIDForFinding(f1)
	if err != nil {
		t.Fatal(err)
	}
	archiveID, snapshot := archiveIssueSnapshot(t, d, taskID)

	// Let the worker dissolve the now-empty issue before restoring.
	if _, err := d.ConsumeFindingCaseRecomputeQueue(50); err != nil {
		t.Fatal(err)
	}
	if c, err := d.GetFindingCaseByID(caseID); err != nil || c.State != FindingCaseDissolved {
		t.Fatalf("archived issue should be dissolved: %+v %v", c, err)
	}
	archiveIssueRestore(t, d, archiveID, snapshot)

	if got, err := d.FindingCaseIDForFinding(f1); err != nil || got != 0 {
		t.Fatalf("dissolved issue resurrected: case=%d err=%v", got, err)
	}
	suggestions, err := d.ListFindingCaseSuggestions("pending", 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range suggestions {
		if s.Action != SuggestionActionMerge || s.FindingID != f1 && s.FindingID != f2 {
			continue
		}
		hasOther := false
		for _, other := range s.OtherFindingIDs {
			if other == f1 || other == f2 {
				hasOther = true
			}
		}
		if hasOther {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a pending restore suggestion, got %+v", suggestions)
	}
}

func TestFindingCaseArchiveRestoreKeepsBypassFindingIndependent(t *testing.T) {
	d := newFindingCaseTestDB(t)
	taskID, f1, f2 := archiveIssueTestTask(t, d)
	if _, err := d.FindingCaseIDForFinding(f1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET dedup_bypass=TRUE, duplicate_of=NULL WHERE id=$1`, f2); err != nil {
		t.Fatal(err)
	}
	archiveID, snapshot := archiveIssueSnapshot(t, d, taskID)
	archiveIssueRestore(t, d, archiveID, snapshot)

	if got, err := d.FindingCaseIDForFinding(f2); err != nil || got != 0 {
		t.Fatalf("dedup_bypass finding auto re-attached: case=%d err=%v", got, err)
	}
	var bypass bool
	if err := d.QueryRow(`SELECT COALESCE(dedup_bypass,false) FROM findings WHERE id=$1`, f2).Scan(&bypass); err != nil || !bypass {
		t.Fatalf("dedup_bypass flag lost after restore: %v", err)
	}
	var pending int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_case_suggestions WHERE finding_id=$1 AND state='pending'`, f2).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("dedup_bypass finding got %d pending suggestions", pending)
	}
	if _, err := d.ConsumeFindingCaseRecomputeQueue(50); err != nil {
		t.Fatal(err)
	}
	if got, err := d.FindingCaseIDForFinding(f2); err != nil || got != 0 {
		t.Fatalf("dedup_bypass finding attached after reconcile: case=%d err=%v", got, err)
	}
}
