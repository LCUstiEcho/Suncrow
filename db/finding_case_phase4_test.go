package db

import (
	"fmt"
	"testing"
	"time"
)

func TestFindingCaseAssetTreeAndBatchActions(t *testing.T) {
	d := newFindingCaseTestDB(t)
	_, scopeID, task, refA := phase3IssueFixture(t, d, "phase4")
	stamp := time.Now().UnixNano()
	refB := assetPlaneTestRef(t, d, scopeID, "external", "test_ref", fmt.Sprintf("phase4-b-%d", stamp), "Phase4 B")
	vuln := fmt.Sprintf("phase4-%d", stamp)
	mk := func(tag string, ref int64) int64 {
		id, err := d.AddFinding(task.ID, 0, vuln, "phase4 "+tag, SeverityHigh, "s "+tag, "e "+tag, "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, ref); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f1, f2 := mk("a", refA), mk("b", refB)
	c, err := d.CreateGlobalFindingCase("tester", "", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause, Rationale: "same"},
	})
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, c.ID) })

	tree, err := d.BuildFindingCaseAssetTree(c.ID)
	if err != nil {
		t.Fatalf("build case asset tree: %v", err)
	}
	if tree.FindingTotal != 2 || len(tree.Nodes) == 0 {
		t.Fatalf("unexpected case asset tree: total=%d nodes=%d", tree.FindingTotal, len(tree.Nodes))
	}

	res, err := d.BatchFindingCaseAction(FindingCaseBatchRecompute, []int64{c.ID, c.ID, 999999999}, "tester", "")
	if err != nil {
		t.Fatalf("batch recompute: %v", err)
	}
	if res.Requested != 2 || res.Succeeded != 1 || res.Failed != 1 || len(res.Errors) != 1 {
		t.Fatalf("unexpected batch recompute result: %+v", res)
	}
	res, err = d.BatchFindingCaseAction(FindingCaseBatchRegenerate, []int64{c.ID}, "tester", "")
	if err != nil {
		t.Fatalf("batch regenerate: %v", err)
	}
	if res.Succeeded != 1 {
		t.Fatalf("batch regenerate did not queue the report: %+v", res)
	}
	var status string
	if err := d.QueryRow(`SELECT report_status FROM finding_cases WHERE id=$1`, c.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != ReportStatusQueued {
		t.Fatalf("report_status=%q want queued", status)
	}
	if _, err := d.BatchFindingCaseAction(FindingCaseBatchDissolve, []int64{c.ID}, "tester", "   "); err == nil {
		t.Fatalf("batch dissolve without a reason must be rejected")
	}
	res, err = d.BatchFindingCaseAction(FindingCaseBatchDissolve, []int64{c.ID}, "tester", "batch cleanup")
	if err != nil || res.Succeeded != 1 {
		t.Fatalf("batch dissolve failed: res=%+v err=%v", res, err)
	}
	got, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != FindingCaseDissolved {
		t.Fatalf("case state=%q want dissolved", got.State)
	}
	if _, err := d.BatchFindingCaseAction("bogus", []int64{c.ID}, "tester", ""); err == nil {
		t.Fatalf("unknown batch action must be rejected")
	}
}
