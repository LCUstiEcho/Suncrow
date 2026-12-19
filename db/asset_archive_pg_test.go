package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAssetArchivePlaneVisibilityAndFiltering(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_archive_plane"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "archive-plane")
	_, otherScope := mergeTestCompany(t, d, "archive-plane-other")
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}

	seen := time.Now().UTC().Add(-time.Hour)
	archiveRef := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "archive-a", Hostname: "ARCHIVE-A", Seen: seen})
	liveRef := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "archive-b", Hostname: "ARCHIVE-B", Seen: seen})

	if _, err := ValidateArchiveReason(true, "   "); err == nil {
		t.Fatal("archive without reason must be rejected")
	}
	if _, err := ValidateArchiveReason(false, ""); err != nil {
		t.Fatalf("restore without reason must be allowed: %v", err)
	}

	if err := store.SetArchived(AssetPlaneIntranet, scope, archiveRef, true, "tester", "cleanup"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	// Idempotent repeat.
	if err := store.SetArchived(AssetPlaneIntranet, scope, archiveRef, true, "tester", "cleanup"); err != nil {
		t.Fatalf("archive repeat: %v", err)
	}

	live, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if live.Total != 1 || len(live.Items) != 1 || live.Items[0].RefID != liveRef {
		t.Fatalf("default list = total %d items %+v, want only live ref %d", live.Total, live.Items, liveRef)
	}
	archivedFlag := true
	archivedList, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50, Archived: &archivedFlag})
	if err != nil {
		t.Fatal(err)
	}
	if archivedList.Total != 1 || archivedList.Items[0].RefID != archiveRef {
		t.Fatalf("archived list = total %d, want archived ref %d", archivedList.Total, archiveRef)
	}
	if archivedList.Items[0].ArchivedAt == nil || archivedList.Items[0].ArchiveReason != "cleanup" {
		t.Fatalf("archived item did not expose archive info: %+v", archivedList.Items[0])
	}
	overview, err := store.Overview(AssetPlaneIntranet, scope)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Counts["host"] != 1 {
		t.Fatalf("overview host count = %d, want 1 (archived excluded)", overview.Counts["host"])
	}

	// A relation to an archived endpoint is kept and flagged.
	if _, err := d.Exec(`INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id, confidence, evidence)
		VALUES ($1,$2,$3,'trusts','test','1',0.9,'{}'::jsonb)`, scope.ID, liveRef, archiveRef); err != nil {
		t.Fatal(err)
	}
	liveDetail, err := store.Detail(AssetPlaneIntranet, scope, liveRef)
	if err != nil {
		t.Fatal(err)
	}
	relationFlagged := false
	for _, relation := range liveDetail.Relations {
		if relation.OtherRefID == archiveRef && relation.OtherArchived {
			relationFlagged = true
		}
	}
	if !relationFlagged {
		t.Fatalf("relation to archived endpoint not flagged: %+v", liveDetail.Relations)
	}

	// Detail keeps archived rows readable.
	detail, err := store.Detail(AssetPlaneIntranet, scope, archiveRef)
	if err != nil {
		t.Fatalf("detail of archived ref: %v", err)
	}
	if detail.Item.ArchivedAt == nil || detail.Item.ArchivedBy != "tester" {
		t.Fatalf("detail archive info = %+v", detail.Item)
	}

	// Out-of-scope archive must look like not found.
	if err := store.SetArchived(AssetPlaneIntranet, otherScope, archiveRef, false, "tester", ""); !errors.Is(err, ErrAssetPlaneNotFound) {
		t.Fatalf("cross-scope restore err = %v, want ErrAssetPlaneNotFound", err)
	}
	if err := store.SetArchived(AssetPlaneIntranet, unassigned, archiveRef, false, "tester", ""); !errors.Is(err, ErrAssetPlaneNotFound) {
		t.Fatalf("unassigned-scope restore err = %v, want ErrAssetPlaneNotFound", err)
	}

	// Archived refs cannot be merged.
	mergeTarget := liveRef
	var report *AssetMergeReport
	report, err = store.MergePreview(context.Background(), AssetPlaneIntranet, scope, archiveRef, mergeTarget)
	if err == nil || report != nil {
		t.Fatalf("merge preview of archived ref = %+v, %v; want ErrAssetMergeArchived", report, err)
	}
	if !errors.Is(err, ErrAssetMergeArchived) {
		t.Fatalf("merge preview err = %v, want ErrAssetMergeArchived", err)
	}

	// Restore brings it back and writes audit records.
	if err := store.SetArchived(AssetPlaneIntranet, scope, archiveRef, false, "tester", ""); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Total != 2 {
		t.Fatalf("restored list total = %d, want 2", restored.Total)
	}
	var auditCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit WHERE entity_ref_id=$1 AND action IN ('asset_archive','asset_restore')`, archiveRef).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 2 {
		t.Fatalf("archive audit rows = %d, want 2", auditCount)
	}
}

func TestAssetArchiveExternalFiltering(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_archive_external"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	as := d.Assets()
	store := d.AssetPlanes()

	now := time.Now().UTC()
	var archiveID, liveID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		"archive-a.test", "a.archive-a.test").Scan(&archiveID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		"archive-b.test", "b.archive-b.test").Scan(&liveID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE id = ANY($1::bigint[])`, marshalInt64Array([]int64{archiveID, liveID}))
	})

	if err := as.SetExternalArchived(archiveID, true, "tester", "cleanup"); err != nil {
		t.Fatalf("external archive: %v", err)
	}
	live, err := as.QueryByTypeSorted("subdomain", 50, 0, DefaultAssetSort(), AssetListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || live[0].ID != liveID {
		t.Fatalf("default external list = %+v, want only %d", live, liveID)
	}
	total, err := as.CountByType("subdomain", AssetListFilter{})
	if err != nil || total != 1 {
		t.Fatalf("default external count = %d, %v; want 1", total, err)
	}
	archivedFlag := true
	archived, err := as.QueryByTypeSorted("subdomain", 50, 0, DefaultAssetSort(), AssetListFilter{Archived: &archivedFlag})
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0].ID != archiveID {
		t.Fatalf("archived external list = %+v, want only %d", archived, archiveID)
	}
	if err := as.AttachArchiveInfo(archived); err != nil {
		t.Fatal(err)
	}
	if archived[0].ArchivedAt == nil || archived[0].ArchiveReason != "cleanup" {
		t.Fatalf("archive info not attached: %+v", archived[0])
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := as.Overview(0, false)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Total != 1 {
		t.Fatalf("overview total = %d, want 1 (archived excluded)", ov.Total)
	}

	// Stale archive suggestions exclude the archived external asset and use the
	// shared 30-day threshold.
	oldID := archiveID
	if _, err := d.Exec(`UPDATE assets SET last_seen = $2 WHERE id = $1`, oldID, now.AddDate(0, 0, -40)); err != nil {
		t.Fatal(err)
	}
	suggestions, err := as.ArchiveSuggestions(unassigned, 50)
	if err != nil {
		t.Fatal(err)
	}
	if suggestions.ThresholdDays != AssetFreshnessStaleDays {
		t.Fatalf("threshold days = %d, want %d", suggestions.ThresholdDays, AssetFreshnessStaleDays)
	}
	for _, item := range suggestions.Items {
		if item.AssetID == archiveID {
			t.Fatal("archived asset appeared in archive suggestions")
		}
	}
	if err := as.SetExternalArchived(archiveID, false, "tester", ""); err != nil {
		t.Fatalf("external restore: %v", err)
	}
	suggestions, err = as.ArchiveSuggestions(unassigned, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range suggestions.Items {
		if item.AssetID == archiveID {
			found = true
		}
	}
	if !found {
		t.Fatalf("restored stale asset %d missing from archive suggestions: %+v", archiveID, suggestions.Items)
	}
}

func TestAssetOwnerSuggestions(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_owner_suggestions"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	as := d.Assets()
	companyID, companyScope := mergeTestCompany(t, d, "owner-suggest")
	if _, err := d.Exec(`INSERT INTO network_scopes(owner_scope_id, scope_key, name, cidrs, status) VALUES ($1,$2,$3,$4::text[],'active')`,
		companyScope.ID, "suggest-net", "Suggest Net", marshalStringArray([]string{"10.20.0.0/16"})); err != nil {
		t.Fatal(err)
	}
	// Intranet and cloud refs are constrained to a company at the database
	// layer, so their unassigned suggestion queues are always empty.
	for _, plane := range []string{AssetPlaneIntranet, AssetPlaneCloud} {
		suggestions, err := store.OwnerSuggestions(plane, 50)
		if err != nil {
			t.Fatalf("%s owner suggestions: %v", plane, err)
		}
		if len(suggestions) != 0 {
			t.Fatalf("%s owner suggestions = %+v, want empty", plane, suggestions)
		}
	}

	// External: unassigned asset whose root_domain matches an approved rule.
	rootDomain := "owner-suggest-ext.test"
	if _, err := d.Exec(`INSERT INTO company_scope(company_id, kind, domain, raw, reason, approved_by_operator) VALUES ($1,'domain',$2,$2,'test',TRUE)`,
		companyID, rootDomain); err != nil {
		t.Fatal(err)
	}
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		rootDomain, "www."+rootDomain).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id = $1`, assetID) })
	extSuggestions, err := as.OwnerSuggestions(50)
	if err != nil {
		t.Fatalf("external owner suggestions: %v", err)
	}
	foundExt := false
	for _, item := range extSuggestions {
		if item.AssetID == assetID && item.CompanyID == companyID && item.Basis == "domain_scope" {
			foundExt = true
		}
	}
	if !foundExt {
		t.Fatalf("expected domain_scope suggestion for asset %d company %d, got %+v", assetID, companyID, extSuggestions)
	}
	if err := as.SetExternalArchived(assetID, true, "tester", "cleanup"); err != nil {
		t.Fatalf("archive external asset: %v", err)
	}
	extSuggestions, err = as.OwnerSuggestions(50)
	if err != nil {
		t.Fatalf("external owner suggestions after archive: %v", err)
	}
	for _, item := range extSuggestions {
		if item.AssetID == assetID {
			t.Fatal("archived asset appeared in owner suggestions")
		}
	}
}

func TestAssetPlaneArchiveSuggestions(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_archive_suggestions"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "archive-suggest")

	oldRef := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "old-host", Hostname: "OLD-HOST", Seen: time.Now().UTC().AddDate(0, 0, -40)})
	insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "new-host", Hostname: "NEW-HOST", Seen: time.Now().UTC()})

	list, err := store.ArchiveSuggestions(AssetPlaneIntranet, scope, 50)
	if err != nil {
		t.Fatal(err)
	}
	if list.ThresholdDays != AssetFreshnessStaleDays {
		t.Fatalf("threshold days = %d, want %d", list.ThresholdDays, AssetFreshnessStaleDays)
	}
	if len(list.Items) != 1 || list.Items[0].RefID != oldRef {
		t.Fatalf("archive suggestions = %+v, want only %d", list.Items, oldRef)
	}
}
