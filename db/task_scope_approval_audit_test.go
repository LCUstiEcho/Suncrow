package db

import (
	"fmt"
	"testing"
)

// TestOperatorApprovalKeepsProposerAndRecordsApprover pins the audit contract:
// promoting an agent row must keep source='agent' (who proposed it), record the
// approving operator, and update the same row instead of creating a duplicate.
func TestOperatorApprovalKeepsProposerAndRecordsApprover(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	task, err := d.CreateTask("scope approval audit", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	domain := fmt.Sprintf("approval-audit-%d.invalid", task.ID)
	agentRow, err := assets.AddAgentScope(task.ID, "root_domain", domain, "agent proposal", "agent")
	if err != nil {
		t.Fatal(err)
	}
	if agentRow.ApprovedByOperator || agentRow.Source != "agent" {
		t.Fatalf("agent row: %+v", agentRow)
	}
	rows, err := assets.ListTaskScope(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("scope rows = %+v, want one", rows)
	}
	originalID := rows[0].ID

	approved, err := assets.AddOperatorScopeAs(task.ID, "root_domain", domain, "operator approval", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if approved.ID != originalID {
		t.Fatalf("approval created a new row: id=%d want %d (%+v)", approved.ID, originalID, approved)
	}
	if approved.Source != "agent" {
		t.Fatalf("approval overwrote proposer source: %+v", approved)
	}
	if !approved.ApprovedByOperator || approved.ApprovedBy != "alice" || approved.ApprovedAt == nil {
		t.Fatalf("approval audit not recorded: %+v", approved)
	}
	if approved.Expanded {
		t.Fatalf("operator approval must clear expanded: %+v", approved)
	}

	// An empty actor (unauthenticated/internal caller) must not erase the
	// previously recorded approver.
	reapproved, err := assets.AddOperatorScope(task.ID, "root_domain", domain, "reapproval")
	if err != nil {
		t.Fatal(err)
	}
	if reapproved.ApprovedBy != "alice" {
		t.Fatalf("reapproval cleared approver: %+v", reapproved)
	}

	rows, err = assets.ListTaskScope(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != originalID {
		t.Fatalf("approval duplicated the row: %+v", rows)
	}
}

// TestApprovedAutoScopeIsDeclaredForCoverage pins the declared-scope fallback:
// an auto row promoted by an operator keeps source='auto' for provenance, but
// must still count as declared scope for coverage.
func TestApprovedAutoScopeIsDeclaredForCoverage(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	task, err := d.CreateTask("approved auto coverage", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	domain := fmt.Sprintf("approved-auto-%d.invalid", task.ID)
	assetID, err := assets.UpsertRootDomain(UpsertRootDomainReq{Domain: domain, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := assets.DeleteByIDs([]int64{assetID})
		cleanupErr(t, "asset", err)
	})

	if err := assets.upsertTaskScope(TaskScope{TaskID: task.ID, Kind: "root_domain", Domain: domain}); err != nil {
		t.Fatal(err)
	}
	cov, err := assets.TaskCoverageWithSources(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cov.Denominator != 0 {
		t.Fatalf("unapproved auto scope counted toward coverage: %+v", cov)
	}

	approved, err := assets.AddOperatorScopeAs(task.ID, "root_domain", domain, "operator approval", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if approved.Source != "auto" {
		t.Fatalf("approval overwrote auto provenance: %+v", approved)
	}
	cov, err = assets.TaskCoverageWithSources(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cov.Denominator != 1 {
		t.Fatalf("approved auto scope not declared for coverage: %+v", cov)
	}
}
