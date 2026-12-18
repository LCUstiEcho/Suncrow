package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func TestResolveOwnerScopeRejectsConflicts(t *testing.T) {
	d, err := Open(scratchDSN(t, "ingest_scope_conflicts"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	stamp := time.Now().UnixNano()
	companyA, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Scope Conflict A %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyA, true) })
	companyB, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Scope Conflict B %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyB, true) })

	store := d.AssetPlanes()
	scopeA, err := store.ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.ResolveOwnerScope("all", 0, false)
	if err != nil || all.Kind != "all" {
		t.Fatalf("resolve all = %+v err=%v", all, err)
	}
	if same, err := store.ResolveOwnerScope(fmt.Sprintf("company:%d", companyA), companyA, false); err != nil || same.CompanyID == nil || *same.CompanyID != companyA {
		t.Fatalf("matching owner_scope/company_id = %+v err=%v", same, err)
	}
	for _, tc := range []struct {
		name       string
		raw        string
		companyID  int64
		unassigned bool
	}{
		{"all conflicts with company", "all", companyA, false},
		{"all conflicts with unassigned", "all", 0, true},
		{"company conflicts with other company", fmt.Sprintf("company:%d", companyA), companyB, false},
		{"company conflicts with unassigned", fmt.Sprintf("company:%d", companyA), 0, true},
		{"unassigned conflicts with company", "unassigned", companyA, false},
		{"negative company", "", -1, false},
		{"blank company conflicts with unassigned", "", companyA, true},
	} {
		if _, err := store.ResolveOwnerScope(tc.raw, tc.companyID, tc.unassigned); err == nil {
			t.Fatalf("%s: expected conflict error", tc.name)
		}
	}
	if unassigned.Kind != "unassigned" || scopeA.Kind != "company" {
		t.Fatalf("unexpected scopes: company=%+v unassigned=%+v", scopeA, unassigned)
	}
}

func TestAssetIngestAllCompaniesExcludesUnassigned(t *testing.T) {
	d, err := Open(scratchDSN(t, "ingest_all_filter"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	stamp := time.Now().UnixNano()
	companyA, _, err := d.Companies().UpsertCompany(fmt.Sprintf("All Filter A %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyA, true) })
	companyB, _, err := d.Companies().UpsertCompany(fmt.Sprintf("All Filter B %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyB, true) })
	store := d.AssetPlanes()
	scopeA, err := store.ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	scopeB, err := store.ResolveOwnerScope("", companyB, false)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}

	insertBatch := func(scopeID int64, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_ingest_batches(owner_scope_id, plane, source_kind, source_id, mode, payload_sha256, status)
VALUES ($1,'external','agent',$2,'observation',$3,'completed') RETURNING id`,
			scopeID, "filter-"+key, fmt.Sprintf("hash-%d-%s", stamp, key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	batchA := insertBatch(scopeA.ID, "a")
	batchB := insertBatch(scopeB.ID, "b")
	batchU := insertBatch(unassigned.ID, "u")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_ingest_batches WHERE id = ANY($1::bigint[])`, []int64{batchA, batchB, batchU})
	})
	insertCandidate := func(scopeID int64, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_candidates(owner_scope_id, plane, kind, candidate_key, source_kind, source_id)
VALUES ($1,'external','subdomain',$2,'agent',$3) RETURNING id`,
			scopeID, fmt.Sprintf("cand-%d-%s", stamp, key), fmt.Sprintf("filter-%s", key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	candA := insertCandidate(scopeA.ID, "a")
	candB := insertCandidate(scopeB.ID, "b")
	candU := insertCandidate(unassigned.ID, "u")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_candidates WHERE id = ANY($1::bigint[])`, []int64{candA, candB, candU})
	})

	svc := d.AssetIngest()
	ctx := context.Background()
	batches, total, err := svc.ListIngestBatches(ctx, IngestBatchFilter{AllCompanies: true, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, b := range batches {
		seen[b.ID] = true
	}
	if !seen[batchA] || !seen[batchB] || seen[batchU] {
		t.Fatalf("all-company batches = %v, want A and B but not unassigned", seen)
	}
	if total < 2 {
		t.Fatalf("all-company total = %d, want >= 2", total)
	}

	unassignedBatches, unassignedTotal, err := svc.ListIngestBatches(ctx, IngestBatchFilter{OwnerScopeID: unassigned.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if unassignedTotal < 1 || len(unassignedBatches) == 0 || unassignedBatches[0].ID != batchU {
		t.Fatalf("unassigned batches = %+v total=%d, want batch %d", unassignedBatches, unassignedTotal, batchU)
	}

	candidates, candTotal, err := svc.ListCandidates(ctx, AssetCandidateFilter{AllCompanies: true, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	candSeen := map[int64]bool{}
	for _, c := range candidates {
		candSeen[c.ID] = true
	}
	if !candSeen[candA] || !candSeen[candB] || candSeen[candU] {
		t.Fatalf("all-company candidates = %v, want A and B but not unassigned", candSeen)
	}
	if candTotal < 2 {
		t.Fatalf("all-company candidate total = %d, want >= 2", candTotal)
	}

	if _, _, err := svc.ListIngestBatches(ctx, IngestBatchFilter{}); !assetplane.IsIngestError(err, "owner_company_required") {
		t.Fatalf("empty batch filter error = %v, want owner_company_required", err)
	}
	if _, _, err := svc.ListCandidates(ctx, AssetCandidateFilter{}); !assetplane.IsIngestError(err, "owner_company_required") {
		t.Fatalf("empty candidate filter error = %v, want owner_company_required", err)
	}
	if _, err := svc.GetIngestBatch(ctx, 0, assetplane.PlaneExternal, batchA); !assetplane.IsIngestError(err, "owner_company_required") {
		t.Fatalf("zero scope batch read error = %v, want owner_company_required", err)
	}
}

func TestCloudIngestRequiresCompanyScope(t *testing.T) {
	d, err := Open(scratchDSN(t, "cloud_company_required"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano()
	if _, err := store.SaveSource(unassigned, AssetPlaneCloud, 0, AssetPlaneSourceInput{
		SourceKind: "entra_directory", SourceKey: fmt.Sprintf("cloud-unassigned-%d", stamp),
		Name: "Unassigned cloud source", Config: map[string]any{
			"tenant_id": "00000000-0000-0000-0000-000000000011",
			"client_id": "00000000-0000-0000-0000-000000000012",
		},
		Credentials: map[string]string{"client_secret": "test-secret"},
	}); !errors.Is(err, ErrCloudCompanyRequired) {
		t.Fatalf("cloud source on unassigned error = %v, want ErrCloudCompanyRequired", err)
	}
	if _, err := newPlaneIngestTx(d, unassigned.ID, AssetPlaneCloud, "entra_directory", 1, time.Now()); !errors.Is(err, ErrCloudCompanyRequired) {
		t.Fatalf("cloud ingest tx on unassigned error = %v, want ErrCloudCompanyRequired", err)
	}
	svc := d.AssetIngest()
	if _, err := svc.ApplyEntraSnapshot(unassigned.ID, assetplane.SourceRuntime{ID: 1, SourceKind: "entra_directory"},
		&assetplane.EntraSnapshot{TenantID: "00000000-0000-0000-0000-000000000011", StartedAt: time.Now().UTC(), Full: true}); !errors.Is(err, ErrCloudCompanyRequired) {
		t.Fatalf("ApplyEntraSnapshot on unassigned error = %v, want ErrCloudCompanyRequired", err)
	}
}

func TestSnapshotFinalizeOrdersByStartedAtAndLocksSource(t *testing.T) {
	d, err := Open(scratchDSN(t, "snapshot_finalize_order"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, _ := newIngestTestCompany(t, d, "Snapshot Order")
	svc := d.AssetIngest()
	ctx := context.Background()
	stamp := time.Now().UnixNano()

	insertOpenSnapshot := func(key string, started time.Time) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_ingest_snapshots(owner_scope_id, plane, source_kind, source_id, snapshot_key,
    started_at, chunk_count, stale_kinds, manifest_hash, status)
VALUES ($1,'intranet','ad_directory',$2,$3,$4,1,'{host}',$5,'open') RETURNING id`,
			scope.ID, fmt.Sprintf("snapshot-order-%d", stamp), key, started, fmt.Sprintf("manifest-%d-%s", stamp, key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`
INSERT INTO asset_ingest_batches(owner_scope_id, plane, source_kind, source_id, snapshot_id,
    chunk_index, snapshot_final, mode, payload_sha256, status)
VALUES ($1,'intranet','ad_directory',$2,$3,0,TRUE,'full_snapshot',$4,'completed')`,
			scope.ID, fmt.Sprintf("snapshot-order-%d", stamp), id, fmt.Sprintf("payload-%d-%s", stamp, key)); err != nil {
			t.Fatal(err)
		}
		return id
	}

	oldID := insertOpenSnapshot("old", time.Now().UTC().Add(-time.Minute))
	newID := insertOpenSnapshot("new", time.Now().UTC())
	newOut, err := svc.FinalizeSnapshot(ctx, scope.ID, newID, assetplane.PlaneIntranet)
	if err != nil || newOut["status"] != "completed" {
		t.Fatalf("finalize newer snapshot = %+v err=%v", newOut, err)
	}
	oldOut, err := svc.FinalizeSnapshot(ctx, scope.ID, oldID, assetplane.PlaneIntranet)
	if err != nil && !assetplane.IsIngestError(err, "snapshot_not_open") {
		t.Fatalf("finalize older snapshot after newer completed = %+v err=%v", oldOut, err)
	}
	var oldStatus string
	if err := d.QueryRow(`SELECT status FROM asset_ingest_snapshots WHERE id=$1`, oldID).Scan(&oldStatus); err != nil {
		t.Fatal(err)
	}
	if oldStatus != "superseded" {
		t.Fatalf("older snapshot status = %q, want superseded", oldStatus)
	}

	// Concurrent finalize calls for the same source must serialize without
	// deadlocking or surfacing raw database errors.
	for round := 0; round < 4; round++ {
		oldRound := insertOpenSnapshot(fmt.Sprintf("old-%d", round), time.Now().UTC().Add(-time.Minute))
		newRound := insertOpenSnapshot(fmt.Sprintf("new-%d", round), time.Now().UTC().Add(time.Second))
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		wg.Add(2)
		go func(id int64) {
			defer wg.Done()
			if _, err := svc.FinalizeSnapshot(ctx, scope.ID, id, assetplane.PlaneIntranet); err != nil && !assetplane.IsIngestError(err, "snapshot_not_open") {
				errs <- err
			}
		}(oldRound)
		go func(id int64) {
			defer wg.Done()
			if _, err := svc.FinalizeSnapshot(ctx, scope.ID, id, assetplane.PlaneIntranet); err != nil {
				errs <- err
			}
		}(newRound)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d concurrent finalize error: %v", round, err)
		}
		var newStatus string
		if err := d.QueryRow(`SELECT status FROM asset_ingest_snapshots WHERE id=$1`, newRound).Scan(&newStatus); err != nil {
			t.Fatal(err)
		}
		if newStatus != "completed" {
			t.Fatalf("round %d newer snapshot status = %q, want completed", round, newStatus)
		}
		var oldRoundStatus string
		if err := d.QueryRow(`SELECT status FROM asset_ingest_snapshots WHERE id=$1`, oldRound).Scan(&oldRoundStatus); err != nil {
			t.Fatal(err)
		}
		if oldRoundStatus != "completed" && oldRoundStatus != "superseded" {
			t.Fatalf("round %d older snapshot status = %q", round, oldRoundStatus)
		}
		_ = companyID
	}
}
