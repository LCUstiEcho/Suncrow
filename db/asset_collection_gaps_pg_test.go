package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAssetCollectionGapQueueSnoozesClosesAndReopens(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_collection_gaps"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "collection-gaps")
	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("gap-%d.test", stamp)
	if _, err := d.Exec(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $1, $2, 'suspicious')`, root, companyID); err != nil {
		t.Fatalf("insert suspicious asset: %v", err)
	}
	hostKey := fmt.Sprintf("gap-host-%d", stamp)
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", hostKey, hostKey)
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, missing_fields)
VALUES ($1, $2, $3, $3, 'unknown', $4::text[])`, hostRef, scope.ID, hostKey,
		marshalStringArray([]string{"fqdn", "os"})); err != nil {
		t.Fatalf("insert intranet host: %v", err)
	}

	ctx := context.Background()
	results, err := d.CollectionGaps().Refresh(ctx, companyID, "")
	if err != nil {
		t.Fatalf("refresh gaps: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("refresh plane results = %+v, want 3", results)
	}
	page, err := d.CollectionGaps().List(ctx, AssetCollectionGapFilter{
		OwnerScopeID: scope.ID, Plane: AssetPlaneIntranet, Status: AssetGapStatusOpen, Limit: 200,
	})
	if err != nil {
		t.Fatalf("list intranet gaps: %v", err)
	}
	var missing *AssetCollectionGap
	for index := range page.Items {
		if page.Items[index].GapCode == "missing_fields" && page.Items[index].AssetRefID != nil &&
			*page.Items[index].AssetRefID == hostRef {
			missing = &page.Items[index]
			break
		}
	}
	if missing == nil || len(missing.MissingFields) != 2 {
		t.Fatalf("missing-field gap = %+v, want host %d with 2 fields", missing, hostRef)
	}
	if missing.AttemptCount != 1 || missing.LastAttemptAt == nil {
		t.Fatalf("first refresh must record an attempt: %+v", missing)
	}

	until := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	snoozed, err := d.CollectionGaps().Snooze(ctx, missing.ID, AssetGapSnoozeInput{
		Reason: "waiting for directory owner", SnoozedUntil: until,
	})
	if err != nil {
		t.Fatalf("snooze gap: %v", err)
	}
	if snoozed.Status != AssetGapStatusSnoozed || snoozed.SnoozedUntil == nil {
		t.Fatalf("snoozed gap = %+v", snoozed)
	}
	if _, err := d.CollectionGaps().Refresh(ctx, companyID, AssetPlaneIntranet); err != nil {
		t.Fatalf("refresh after snooze: %v", err)
	}
	afterRefresh, err := d.CollectionGaps().Get(ctx, missing.ID)
	if err != nil || afterRefresh.Status != AssetGapStatusSnoozed {
		t.Fatalf("snooze did not survive refresh: %+v / %v", afterRefresh, err)
	}
	if afterRefresh.AttemptCount != 2 || afterRefresh.LastAttemptAt == nil {
		t.Fatalf("repeated refresh must advance attempt history: %+v", afterRefresh)
	}

	if _, err := d.Exec(`UPDATE intranet_hosts SET missing_fields='{}'::text[] WHERE ref_id=$1`, hostRef); err != nil {
		t.Fatalf("clear missing fields: %v", err)
	}
	if _, err := d.CollectionGaps().Refresh(ctx, companyID, AssetPlaneIntranet); err != nil {
		t.Fatalf("refresh after completion: %v", err)
	}
	closed, err := d.CollectionGaps().Get(ctx, missing.ID)
	if err != nil || closed.Status != AssetGapStatusClosed || closed.CloseReason != "collection_condition_cleared" {
		t.Fatalf("gap after completion = %+v / %v", closed, err)
	}

	if _, err := d.Exec(`UPDATE asset_collection_gaps SET snoozed_until=now()-interval '1 minute', status='snoozed' WHERE id=$1`, missing.ID); err != nil {
		t.Fatalf("expire snooze: %v", err)
	}
	if _, err := d.CollectionGaps().List(ctx, AssetCollectionGapFilter{OwnerScopeID: scope.ID, Limit: 1}); err != nil {
		t.Fatalf("list after expired snooze: %v", err)
	}
	reopened, err := d.CollectionGaps().Get(ctx, missing.ID)
	if err != nil || reopened.Status != AssetGapStatusOpen {
		t.Fatalf("expired snooze did not reopen: %+v / %v", reopened, err)
	}

	sourceName := fmt.Sprintf("unsupported-%d", stamp)
	var sourceID int64
	if err := d.QueryRow(`INSERT INTO asset_plane_sources(
    owner_scope_id, plane, source_kind, source_key, name, enabled, status, last_success_at, stale_after
) VALUES($1,'cloud','entra_directory',$2,$3,true,'ready',now(),now()+interval '1 day') RETURNING id`,
		scope.ID, sourceName, sourceName).Scan(&sourceID); err != nil {
		t.Fatalf("insert cloud source: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO asset_plane_capabilities(source_id, capability_key, state, last_error)
VALUES($1,'entra_intune','unsupported','Intune collection disabled in source config')`, sourceID); err != nil {
		t.Fatalf("insert unsupported capability: %v", err)
	}
	if _, err := d.CollectionGaps().Refresh(ctx, companyID, AssetPlaneCloud); err != nil {
		t.Fatalf("refresh unsupported capability: %v", err)
	}
	capabilityPage, err := d.CollectionGaps().List(ctx, AssetCollectionGapFilter{
		OwnerScopeID: scope.ID, Plane: AssetPlaneCloud, Suggested: "manual_fix", Limit: 200,
	})
	if err != nil {
		t.Fatalf("list capability gaps: %v", err)
	}
	foundUnsupported := false
	for _, item := range capabilityPage.Items {
		if item.GapCode == fmt.Sprintf("source_capability_unsupported:%d:entra_intune", sourceID) &&
			item.SourceID != nil && *item.SourceID == sourceID && item.ReasonCategory == "source_unsupported" {
			foundUnsupported = true
			break
		}
	}
	if !foundUnsupported {
		t.Fatalf("unsupported capability gap missing from %+v", capabilityPage.Items)
	}
}
