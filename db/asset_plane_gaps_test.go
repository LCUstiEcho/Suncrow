package db

import (
	"fmt"
	"testing"
	"time"
)

func TestTopGapItemsOrdersByMissingFieldCount(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_plane_gaps"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Gap Test %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	insertHost := func(key string, missing []string, seen time.Time) int64 {
		t.Helper()
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, key)
		if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, missing_fields, last_seen)
			VALUES ($1,$2,$3,$3,'unknown',$4::text[],$5)`, ref, scope.ID, key, marshalStringArray(missing), seen); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	base := time.Now().UTC().Truncate(time.Second)
	manyMissing := insertHost(fmt.Sprintf("many-%d", stamp), []string{"fqdn", "os", "mac"}, base.Add(-2*time.Hour))
	fewMissing := insertHost(fmt.Sprintf("few-%d", stamp), []string{"os"}, base)
	_ = insertHost(fmt.Sprintf("none-%d", stamp), nil, base.Add(time.Hour))

	items, err := store.TopGapItems(AssetPlaneIntranet, scope, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("gap items = %+v, want 2 (hosts without gaps are excluded)", items)
	}
	if items[0].RefID != manyMissing || items[1].RefID != fewMissing {
		t.Fatalf("gap order = [%d %d], want [%d %d] (more missing fields first)", items[0].RefID, items[1].RefID, manyMissing, fewMissing)
	}
	if items[0].Kind != "host" || len(items[0].MissingFields) != 3 {
		t.Fatalf("first gap item = %+v, want host with 3 missing fields", items[0])
	}
	limited, err := store.TopGapItems(AssetPlaneIntranet, scope, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 || limited[0].RefID != manyMissing {
		t.Fatalf("limited gap items = %+v, want [%d]", limited, manyMissing)
	}

	cloud, err := store.TopGapItems(AssetPlaneCloud, scope, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud) != 0 {
		t.Fatalf("cloud gap items = %+v, want none for this company", cloud)
	}
}
