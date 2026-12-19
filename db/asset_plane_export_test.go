package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetPlaneExportSnapshotIsRepeatableRead(t *testing.T) {
	d, err := Open(scratchDSN(t, "plane_export"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Plane Export %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	insertHost := func(suffix string) int64 {
		t.Helper()
		key := fmt.Sprintf("export-host-%d-%s", stamp, suffix)
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, "EXPORT-"+suffix)
		if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, ip_addresses, join_state) VALUES ($1,$2,$3,$4,$5::text[],'workgroup')`,
			ref, scope.ID, key, "EXPORT-"+suffix, marshalStringArray([]string{"10.92.0.1"})); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	firstRef := insertHost("a")
	if _, err := d.Exec(`UPDATE asset_refs SET tags='{export}' WHERE id=$1`, firstRef); err != nil {
		t.Fatal(err)
	}

	exp, err := store.BeginAssetPlaneExport(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Type: "host", Sort: "name", Order: "asc"}, 1)
	if err != nil {
		t.Fatalf("begin export: %v", err)
	}
	defer exp.Close()
	if exp.Total() != 1 {
		t.Fatalf("export total = %d, want 1", exp.Total())
	}
	page, err := exp.NextPage()
	if err != nil || len(page) != 1 || page[0].RefID != firstRef || len(page[0].Tags) != 1 || page[0].Tags[0] != "export" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	// A concurrent writer after the snapshot must not appear in later pages.
	insertHost("b")
	if rest, err := exp.NextPage(); err != nil || len(rest) != 0 {
		t.Fatalf("later page = %+v, %v", rest, err)
	}

	tagged, err := store.BeginAssetPlaneExport(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Type: "host", Tag: "export"}, 50)
	if err != nil {
		t.Fatalf("begin tag export: %v", err)
	}
	defer tagged.Close()
	if tagged.Total() != 1 {
		t.Fatalf("tag export total = %d, want 1", tagged.Total())
	}
	if _, err := store.BeginAssetPlaneExport(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Sort: "bogus"}, 50); err == nil {
		t.Fatal("invalid sort accepted by export")
	}
	if kinds := AssetPlaneKinds(AssetPlaneCloud); len(kinds) != 4 || kinds[0] != "aad_tenant" {
		t.Fatalf("cloud kinds = %v", kinds)
	}
	if kind, err := NormalizeAssetPlaneKind(AssetPlaneIntranet, "host"); err != nil || kind != "host" {
		t.Fatalf("normalize kind = %q, %v", kind, err)
	}
	if _, err := NormalizeAssetPlaneKind(AssetPlaneIntranet, "aad_tenant"); err == nil {
		t.Fatal("cross-plane kind accepted")
	}
}
