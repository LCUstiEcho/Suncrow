package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCompanyAssetSnapshotsCaptureAndExcludeInactive(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_asset_snapshots"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	assets := d.Assets()
	companyID, scope := mergeTestCompany(t, d, "snapshot-capture")
	otherCompanyID, _ := mergeTestCompany(t, d, "snapshot-capture-other")
	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("snap-%d.test", stamp)

	insertAsset := func(domain, quality string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $1, $2, $3) RETURNING id`, domain, companyID, quality).Scan(&id); err != nil {
			t.Fatalf("insert asset %s: %v", domain, err)
		}
		return id
	}
	insertAsset("a1."+root, "ok")
	insertAsset("a2."+root, "suspicious")
	archivedAsset := insertAsset("archived."+root, "ok")
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at = now()
WHERE plane = 'external' AND local_id = $1 AND kind = 'subdomain'`, archivedAsset); err != nil {
		t.Fatalf("archive external asset: %v", err)
	}

	hostKey := fmt.Sprintf("snap-host-%d", stamp)
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", hostKey, hostKey)
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, missing_fields)
VALUES ($1, $2, $3, $3, 'unknown', $4::text[])`, hostRef, scope.ID, hostKey,
		marshalStringArray([]string{"fqdn", "os"})); err != nil {
		t.Fatalf("insert intranet host: %v", err)
	}
	tenantKey := fmt.Sprintf("snap-tenant-%d", stamp)
	cloudRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", tenantKey, tenantKey)
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, sync_status)
VALUES ($1, $2, $3, $3, 'ready')`, cloudRef, scope.ID, tenantKey); err != nil {
		t.Fatalf("insert cloud tenant: %v", err)
	}

	snapshot, err := assets.CreateCompanyAssetSnapshot(companyID, "tester", "baseline")
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if snapshot.ID == 0 || snapshot.CreatedAt.IsZero() || snapshot.CreatedBy != "tester" || snapshot.Note != "baseline" {
		t.Fatalf("created snapshot header = %+v", snapshot)
	}
	summary := snapshot.Summary
	if summary.Planes != (CompanyAssetSnapshotPlanes{External: 2, Intranet: 1, Cloud: 1, Total: 4}) {
		t.Fatalf("planes = %+v, want external=2 intranet=1 cloud=1 total=4 (archived excluded)", summary.Planes)
	}
	if summary.Coverage.External.Total != 2 || summary.Coverage.External.GapCount != 1 {
		t.Fatalf("external coverage = %+v, want total=2 gap_count=1", summary.Coverage.External)
	}
	if summary.Coverage.Intranet.Total != 1 || summary.Coverage.Intranet.GapCount != 1 {
		t.Fatalf("intranet coverage = %+v, want total=1 gap_count=1", summary.Coverage.Intranet)
	}
	if summary.Coverage.Cloud.Total != 1 {
		t.Fatalf("cloud coverage = %+v, want total=1", summary.Coverage.Cloud)
	}
	if summary.Priority == nil || summary.Priority.Total != 1 || summary.Priority.Scored != 0 ||
		summary.Priority.Bands.Unscored != 1 {
		t.Fatalf("priority distribution = %+v, want total=1 unscored=1 (suspicious and archived excluded)", summary.Priority)
	}
	if len(summary.MissingTop.Intranet) != 1 || summary.MissingTop.Intranet[0].RefID != hostRef ||
		len(summary.MissingTop.Intranet[0].MissingFields) != 2 {
		t.Fatalf("intranet missing top = %+v, want host %d with 2 missing fields", summary.MissingTop.Intranet, hostRef)
	}
	if summary.MissingTop.Cloud == nil || summary.Relations == nil {
		t.Fatalf("empty collections must be [] not null: relations=%v cloud=%v", summary.Relations, summary.MissingTop.Cloud)
	}

	loaded, err := assets.GetCompanyAssetSnapshot(companyID, snapshot.ID)
	if err != nil || loaded == nil {
		t.Fatalf("get snapshot: %v / %v", loaded, err)
	}
	if loaded.Summary.Planes != summary.Planes || loaded.Summary.Priority.Total != summary.Priority.Total ||
		len(loaded.Summary.MissingTop.Intranet) != 1 || loaded.Note != "baseline" {
		t.Fatalf("reloaded snapshot = %+v", loaded)
	}
	crossCompany, err := assets.GetCompanyAssetSnapshot(otherCompanyID, snapshot.ID)
	if err != nil || crossCompany != nil {
		t.Fatalf("cross-company snapshot lookup = %+v / %v, want nil/nil", crossCompany, err)
	}

	// A later snapshot sees the new asset; the earlier one stays frozen.
	insertAsset("a3."+root, "ok")
	second, err := assets.CreateCompanyAssetSnapshot(companyID, "tester2", "")
	if err != nil {
		t.Fatalf("create second snapshot: %v", err)
	}
	if second.Summary.Planes.External != 3 || second.Summary.Planes.Total != 5 {
		t.Fatalf("second snapshot planes = %+v, want external=3 total=5", second.Summary.Planes)
	}
	if second.Summary.Priority.Total != 2 {
		t.Fatalf("second snapshot priority = %+v, want total=2", second.Summary.Priority)
	}
	refetched, err := assets.GetCompanyAssetSnapshot(companyID, snapshot.ID)
	if err != nil || refetched == nil || refetched.Summary.Planes.External != 2 {
		t.Fatalf("first snapshot changed after new asset: %+v / %v", refetched, err)
	}

	list, err := assets.ListCompanyAssetSnapshots(companyID, 0)
	if err != nil {
		t.Fatalf("list snapshots: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != snapshot.ID {
		t.Fatalf("snapshot list order = %+v, want newest first", list)
	}
}

func TestCompanyAssetSnapshotNoteLimit(t *testing.T) {
	tooLong := strings.Repeat("审", CompanyAssetSnapshotNoteMaxRunes+1)
	if err := ValidateCompanyAssetSnapshotNote(tooLong); err == nil {
		t.Fatal("expected 501-character note to be rejected")
	}
	if err := ValidateCompanyAssetSnapshotNote(strings.Repeat("审", CompanyAssetSnapshotNoteMaxRunes)); err != nil {
		t.Fatalf("500-character note must be accepted: %v", err)
	}
}
