package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestExternalAssetGapRefreshStateCoalescesAndKeepsNewRequests(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_gap_refresh_state"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "gap-refresh-state")
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain, company_id, quality)
VALUES ('subdomain', $1, $2, 'ok') RETURNING id`,
		fmt.Sprintf("gap-refresh-%d.test", time.Now().UnixNano()), companyID).Scan(&assetID); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	refKey := fmt.Sprintf("asset:%d", assetID)
	if _, err := d.Exec(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id, display_name)
VALUES ($1, 'external', 'subdomain', $2, $3, $4)
ON CONFLICT DO NOTHING`, scope.ID, refKey, assetID, refKey); err != nil {
		t.Fatalf("insert external asset ref: %v", err)
	}
	if _, err := d.Exec(`DELETE FROM asset_gap_refresh_state WHERE owner_scope_id=$1`, scope.ID); err != nil {
		t.Fatalf("reset state after ref trigger: %v", err)
	}

	ctx := context.Background()
	for index := 0; index < 3; index++ {
		if _, err := d.MarkExternalAssetGapRefresh(ctx, []int64{assetID}); err != nil {
			t.Fatalf("mark refresh %d: %v", index, err)
		}
	}
	var requested, completed int64
	if err := d.QueryRow(`SELECT requested_seq, completed_seq
FROM asset_gap_refresh_state WHERE owner_scope_id=$1 AND plane='external'`, scope.ID).
		Scan(&requested, &completed); err != nil {
		t.Fatalf("read coalesced state: %v", err)
	}
	if requested != 1 || completed != 0 {
		t.Fatalf("coalesced state = %d/%d, want 1/0 before claim", requested, completed)
	}
	if _, err := d.Exec(`UPDATE asset_gap_refresh_state SET available_at=now()
WHERE owner_scope_id=$1 AND plane='external'`, scope.ID); err != nil {
		t.Fatalf("make claim available: %v", err)
	}

	claim, err := d.ClaimExternalAssetGapRefresh(ctx, "test-worker", time.Minute)
	if err != nil || claim == nil {
		t.Fatalf("claim refresh = %+v / %v", claim, err)
	}
	if claim.CompanyID != companyID || claim.RequestedSeq != 1 {
		t.Fatalf("claim = %+v, want company %d seq 1", claim, companyID)
	}
	if second, err := d.ClaimExternalAssetGapRefresh(ctx, "second-worker", time.Minute); err != nil || second != nil {
		t.Fatalf("leased scope claimed twice: %+v / %v", second, err)
	}

	for index := 0; index < 2; index++ {
		if _, err := d.MarkExternalAssetGapRefresh(ctx, []int64{assetID}); err != nil {
			t.Fatalf("mark during lease: %v", err)
		}
	}
	if err := d.CompleteExternalAssetGapRefresh(ctx, claim, "test-worker"); err != nil {
		t.Fatalf("complete refresh: %v", err)
	}
	if err := d.QueryRow(`SELECT requested_seq, completed_seq
FROM asset_gap_refresh_state WHERE owner_scope_id=$1 AND plane='external'`, scope.ID).
		Scan(&requested, &completed); err != nil {
		t.Fatalf("read state after completion: %v", err)
	}
	if requested != 2 || completed != 1 {
		t.Fatalf("state after completion = %d/%d, want 2/1", requested, completed)
	}
	if _, err := d.Exec(`UPDATE asset_gap_refresh_state SET available_at=now()
WHERE owner_scope_id=$1 AND plane='external'`, scope.ID); err != nil {
		t.Fatalf("make second claim available: %v", err)
	}
	next, err := d.ClaimExternalAssetGapRefresh(ctx, "test-worker", time.Minute)
	if err != nil || next == nil || next.RequestedSeq != 2 {
		t.Fatalf("next claim = %+v / %v, want seq 2", next, err)
	}
	if err := d.FailExternalAssetGapRefresh(ctx, next, "test-worker", fmt.Errorf("synthetic failure")); err != nil {
		t.Fatalf("fail refresh: %v", err)
	}
	var lastError string
	if err := d.QueryRow(`SELECT completed_seq, last_error
FROM asset_gap_refresh_state WHERE owner_scope_id=$1 AND plane='external'`, scope.ID).
		Scan(&completed, &lastError); err != nil {
		t.Fatalf("read failed state: %v", err)
	}
	if completed != 1 || lastError != "synthetic failure" {
		t.Fatalf("failed state = completed %d error %q", completed, lastError)
	}

	blocker, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin blocker transaction: %v", err)
	}
	scopeKey := fmt.Sprintf("asset-gap-refresh:scope:%d:external", scope.ID)
	if _, err := blocker.ExecContext(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, scopeKey); err != nil {
		blocker.Rollback()
		t.Fatalf("take refresh scope lock: %v", err)
	}
	if _, err := d.CollectionGaps().Refresh(ctx, companyID, AssetPlaneExternal); !errors.Is(err, ErrAssetGapRefreshBusy) {
		blocker.Rollback()
		t.Fatalf("concurrent refresh error = %v, want ErrAssetGapRefreshBusy", err)
	}
	_ = blocker.Rollback()
}
