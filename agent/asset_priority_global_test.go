package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestRecomputeGlobalAssetPrioritiesIsTaskIndependent(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	marker := fmt.Sprintf("global-priority-%d", time.Now().UnixNano())

	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })

	var assetID int64
	domain := marker + ".example.test"
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		domain, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })

	result, err := RecomputeGlobalAssetPriorities(context.Background(), d.Assets(), &companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.AssetCount != 1 || result.EntryCount < 1 {
		t.Fatalf("refresh result=%+v, want one asset and at least one entry", result)
	}

	entries, total, err := d.Assets().ListGlobalAssetPriorityExplanations(&companyID, false, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total < 1 || len(entries) < 1 {
		t.Fatalf("persisted global entries total=%d len=%d, want at least one", total, len(entries))
	}
	var stored *json.RawMessage
	for i := range entries {
		if entries[i].AssetID == assetID {
			stored = &entries[i].Reasons
			break
		}
	}
	if stored == nil {
		t.Fatalf("refreshed score for asset %d was not persisted", assetID)
	}
	var reasons []map[string]any
	if err := json.Unmarshal(*stored, &reasons); err != nil {
		t.Fatal(err)
	}
	if len(reasons) == 0 {
		t.Fatal("global score has no selection reason")
	}
	if _, ok := reasons[0]["recommended_actions"]; ok {
		t.Fatalf("task-specific recommended_actions leaked into global score: %s", string(*stored))
	}

	single, err := RecomputeGlobalAssetPriorityByID(context.Background(), d.Assets(), assetID)
	if err != nil {
		t.Fatal(err)
	}
	if single.AssetCount != 1 || single.EntryCount < 1 {
		t.Fatalf("single-asset refresh result=%+v, want one asset and at least one entry", single)
	}
	if _, err := RecomputeGlobalAssetPriorityByID(context.Background(), d.Assets(), 999999999999); !errors.Is(err, ErrAssetPriorityNotFound) {
		t.Fatalf("missing asset error=%v, want ErrAssetPriorityNotFound", err)
	}
}

func TestPriorityCandidatesBlockInjectsStoredSnapshotsAndMarksBlockedActions(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	marker := fmt.Sprintf("planner-priority-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		marker+".example.test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	if _, err := RecomputeGlobalAssetPriorities(context.Background(), d.Assets(), &companyID, false); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTask("planner priority block", "probe approved asset", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	})
	if _, err := d.Exec(`INSERT INTO task_scope(task_id,kind,company_id,source,approved_by_operator,approved_by,approved_at)
VALUES($1,'company',$2,'manual',true,'tester',now())`, task.ID, companyID); err != nil {
		t.Fatal(err)
	}
	ts := &ToolSet{as: d.Assets(), taskID: task.ID}
	block := ts.priorityCandidatesBlock(context.Background(), 5)
	if block == "" || !strings.Contains(block, marker+".example.test") || !strings.Contains(block, "basis=inspection_only") {
		t.Fatalf("planner priority block missing stored candidate:\n%s", block)
	}
	if _, err := d.Assets().RecordAssetEntryAction(db.AssetEntryActionInput{
		AssetID: assetID, ActionType: "review_profile_gaps", Result: "blocked",
		ExecutedAt: func() *time.Time { now := time.Now().UTC(); return &now }(),
		ErrorText:  "policy denied",
	}); err != nil {
		t.Fatal(err)
	}
	block = ts.priorityCandidatesBlock(context.Background(), 5)
	if !strings.Contains(block, "BLOCKED ") || !strings.Contains(block, "policy denied") {
		t.Fatalf("planner priority block did not explain blocked candidate:\n%s", block)
	}
}
