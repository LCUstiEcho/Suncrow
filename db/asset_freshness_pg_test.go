package db

import (
	"errors"
	"testing"
	"time"
)

func TestAssetFreshnessBoundarySQL(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_freshness_boundary"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	rows, err := d.Query(`WITH clock AS (SELECT now() AS t),
cases(label, value) AS (
    SELECT '7d', t - interval '7 days' FROM clock
    UNION ALL SELECT '8d', t - interval '8 days' FROM clock
    UNION ALL SELECT '30d', t - interval '30 days' FROM clock
    UNION ALL SELECT '31d', t - interval '31 days' FROM clock
    UNION ALL SELECT 'null', NULL::timestamptz FROM clock
)
SELECT label, ` + assetFreshnessCaseSQL("value") + ` FROM cases`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := map[string]string{
		"7d":   string(AssetFreshnessActive),
		"8d":   string(AssetFreshnessAging),
		"30d":  string(AssetFreshnessAging),
		"31d":  string(AssetFreshnessStale),
		"null": string(AssetFreshnessStale),
	}
	seen := 0
	for rows.Next() {
		var label, got string
		if err := rows.Scan(&label, &got); err != nil {
			t.Fatal(err)
		}
		seen++
		if got != want[label] {
			t.Fatalf("freshness(%s) = %q, want %q", label, got, want[label])
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != len(want) {
		t.Fatalf("freshness boundary rows = %d, want %d", seen, len(want))
	}
}

func TestAssetFreshnessExternalFilterSortExportAndFacet(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_freshness_external"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, _ := mergeTestCompany(t, d, "freshness-external")
	store := d.Assets()
	var activeID, agingID, staleID int64
	insert := func(target *int64, label, interval string) {
		t.Helper()
		if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, last_seen)
VALUES ('subdomain', $1, $1, $2, now() - $3::interval) RETURNING id`,
			label+".freshness.test", companyID, interval).Scan(target); err != nil {
			t.Fatalf("insert %s asset: %v", label, err)
		}
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, *target) })
	}
	insert(&activeID, "active", "1 hour")
	insert(&agingID, "aging", "10 days")
	insert(&staleID, "stale", "40 days")

	for _, tc := range []struct {
		freshness string
		wantID    int64
	}{
		{string(AssetFreshnessActive), activeID},
		{string(AssetFreshnessAging), agingID},
		{string(AssetFreshnessStale), staleID},
	} {
		got, err := store.QueryByCompanySorted(companyID, "subdomain", 50, 0, DefaultAssetSort(),
			AssetListFilter{Freshness: tc.freshness})
		if err != nil {
			t.Fatalf("query freshness=%s: %v", tc.freshness, err)
		}
		if len(got) != 1 || got[0].ID != tc.wantID || got[0].Freshness != tc.freshness {
			t.Fatalf("freshness=%s result = %+v, want id=%d freshness=%s", tc.freshness, got, tc.wantID, tc.freshness)
		}
		count, err := store.CountByCompany(companyID, "subdomain", AssetListFilter{Freshness: tc.freshness})
		if err != nil || count != 1 {
			t.Fatalf("count freshness=%s = %d, %v; want 1", tc.freshness, count, err)
		}
	}

	asc, err := ParseAssetSort("last_seen", "asc")
	if err != nil {
		t.Fatal(err)
	}
	ordered, err := store.QueryByCompanySorted(companyID, "subdomain", 50, 0, asc, AssetListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ordered) != 3 || ordered[0].ID != staleID || ordered[1].ID != agingID || ordered[2].ID != activeID {
		t.Fatalf("last_seen asc order = %+v, want %d,%d,%d", ordered, staleID, agingID, activeID)
	}

	facets, err := store.FacetCountsScoped("subdomain", companyID, false, 12)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, group := range facets.Groups {
		if group.Key != "freshness" {
			continue
		}
		for _, value := range group.Values {
			counts[value.Value] = value.Count
		}
	}
	if counts["active"] != 1 || counts["aging"] != 1 || counts["stale"] != 1 {
		t.Fatalf("freshness facet counts = %+v, want one per bucket", counts)
	}

}

func TestAssetFreshnessPlaneFilterSortFacetAndNull(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_freshness_plane"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	_, scope := mergeTestCompany(t, d, "freshness-plane")
	store := d.AssetPlanes()
	insertHost := func(key string) int64 {
		t.Helper()
		return insertMergeTestHost(t, d, scope.ID, mergeTestHost{
			Key: key, Hostname: key, OS: "Linux", Seen: time.Now(),
		})
	}
	active := insertHost("fresh-active")
	aging := insertHost("fresh-aging")
	stale := insertHost("fresh-stale")
	nullSeen := insertHost("fresh-null")
	for _, tc := range []struct {
		refID    int64
		interval string
		null     bool
	}{
		{active, "1 hour", false},
		{aging, "10 days", false},
		{stale, "40 days", false},
		{nullSeen, "", true},
	} {
		if tc.null {
			if _, err := d.Exec(`UPDATE asset_refs SET last_seen=NULL WHERE id=$1`, tc.refID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if _, err := d.Exec(`UPDATE asset_refs SET last_seen=now() - $2::interval WHERE id=$1`, tc.refID, tc.interval); err != nil {
			t.Fatal(err)
		}
	}

	all, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50, Sort: "last_seen", Order: "asc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 4 || all.Items[0].RefID != nullSeen || all.Items[1].RefID != stale ||
		all.Items[2].RefID != aging || all.Items[3].RefID != active {
		t.Fatalf("plane last_seen asc order = %+v, want null,stale,aging,active", all.Items)
	}
	if all.Items[0].Freshness != string(AssetFreshnessStale) {
		t.Fatalf("null last_seen freshness = %q, want stale", all.Items[0].Freshness)
	}

	staleList, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scope, Limit: 50, Freshness: string(AssetFreshnessStale),
		Sort: "last_seen", Order: "asc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if staleList.Total != 2 || len(staleList.Items) != 2 ||
		staleList.Items[0].RefID != nullSeen || staleList.Items[1].RefID != stale {
		t.Fatalf("stale plane list = %+v, want null then stale", staleList)
	}

	missing, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scope, Limit: 50, Sort: "missing", Order: "asc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing.Items) != 4 || missing.Items[0].RefID != nullSeen {
		t.Fatalf("missing asc secondary last_seen = %+v, want null-seen first", missing.Items)
	}

	facets, err := store.Facets(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, group := range facets {
		if group.Key != "freshness" {
			continue
		}
		for _, value := range group.Values {
			counts[value.Value] = value.Count
		}
	}
	if counts["active"] != 1 || counts["aging"] != 1 || counts["stale"] != 2 {
		t.Fatalf("plane freshness facets = %+v, want active=1 aging=1 stale=2", counts)
	}
	if _, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Freshness: "bogus"}); !errors.Is(err, ErrAssetPlaneInvalidFilter) {
		t.Fatalf("invalid freshness error = %v, want ErrAssetPlaneInvalidFilter", err)
	}

	tenantRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", "fresh-cloud", "Fresh Cloud")
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, sync_status)
VALUES ($1,$2,'fresh-cloud-tenant','Fresh Cloud','ready')`, tenantRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE asset_refs SET last_seen=now() - interval '10 days' WHERE id=$1`, tenantRef); err != nil {
		t.Fatal(err)
	}
	cloud, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneCloud, Owner: scope, Limit: 50, Freshness: string(AssetFreshnessAging),
	})
	if err != nil {
		t.Fatal(err)
	}
	if cloud.Total != 1 || len(cloud.Items) != 1 || cloud.Items[0].Freshness != string(AssetFreshnessAging) {
		t.Fatalf("cloud aging list = %+v", cloud)
	}
	if _, err := store.Facets(AssetPlaneFilter{Plane: AssetPlaneCloud, Owner: scope}); err != nil {
		t.Fatalf("cloud freshness facets: %v", err)
	}
}
