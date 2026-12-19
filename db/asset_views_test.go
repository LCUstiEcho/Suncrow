package db

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

func assetViewTestUser(t *testing.T, d *DB, prefix string) *User {
	t.Helper()
	user, err := d.CreateUser(NewUser{
		Username: fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()),
		Role:     UserRoleOperator,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM users WHERE id=$1`, user.ID) })
	return user
}

func TestAssetSavedViewValidation(t *testing.T) {
	valid := map[string]any{
		"dsl":             `domain="example.test"`,
		"type":            "subdomain",
		"sort":            "priority",
		"order":           "desc",
		"priority_band":   "high",
		"scored":          "true",
		"tag":             "Crown",
		"freshness":       "active",
		"relation_kind":   "trusts",
		"has_relation":    true,
		"visible_columns": []string{"domain", "priority", "company"},
	}
	if _, err := ValidateAssetViewQuery(AssetPlaneExternal, valid); err != nil {
		t.Fatalf("valid external query rejected: %v", err)
	}
	for name, query := range map[string]map[string]any{
		"unknown key":           {"site": "all"},
		"nested object":         {"dsl": map[string]any{"eq": "x"}},
		"bad priority":          {"priority_band": "urgent"},
		"scored number":         {"scored": 1},
		"has_relation number":   {"has_relation": 1},
		"bad relation kind":     {"relation_kind": "not-a-relation"},
		"unknown relation kind": {"relation_kind": "owns"},
		"bad has relation":      {"has_relation": "maybe"},
		"priority ascending":    {"sort": "priority", "order": "asc"},
		"empty columns":         {"visible_columns": []string{}},
		"foreign column":        {"visible_columns": []string{"domain", "operating_system"}},
		"duplicate column":      {"visible_columns": []string{"domain", "domain"}},
		"wrong type for plane":  {"operating_system": "Windows Server 2022"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateAssetViewQuery(AssetPlaneExternal, query); !errors.Is(err, ErrAssetViewInvalidQuery) {
				t.Fatalf("ValidateAssetViewQuery() err = %v, want invalid_query_json", err)
			}
		})
	}
	if _, err := ValidateAssetViewQuery("archive", map[string]any{}); !errors.Is(err, ErrAssetViewInvalidPlane) {
		t.Fatalf("invalid plane err = %v", err)
	}
	if _, err := ValidateAssetViewQuery(AssetPlaneIntranet, map[string]any{
		"operating_system": "Windows Server 2022",
		"join_state":       "ad_domain",
		"missing_fields":   "owner",
		"ip":               "10.0.0.8",
		"freshness":        "stale",
		"relation_kind":    "member_of",
		"has_relation":     "false",
		"visible_columns":  []string{"asset", "roles"},
	}); err != nil {
		t.Fatalf("valid intranet query rejected: %v", err)
	}
	if _, err := ValidateAssetViewQuery(AssetPlaneCloud, map[string]any{
		"tenant_id": "tenant-1", "service_provider": "microsoft",
		"cloud_environment": "global", "sync_status": "ready",
		"freshness": "aging", "relation_kind": "synced_from", "has_relation": false,
		"visible_columns": []string{"asset", "tenant"},
	}); err != nil {
		t.Fatalf("valid cloud query rejected: %v", err)
	}
}

func TestAssetSavedViewsCRUDIsolationAndDefaults(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_views"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	alice := assetViewTestUser(t, d, "asset-view-alice")
	bob := assetViewTestUser(t, d, "asset-view-bob")

	first, err := d.CreateAssetSavedView(alice.ID, AssetSavedViewInput{
		Plane:     AssetPlaneExternal,
		Name:      "High priority",
		QueryJSON: map[string]any{"priority_band": "high", "visible_columns": []string{"domain", "priority"}},
		IsDefault: true,
	})
	if err != nil {
		t.Fatalf("create first view: %v", err)
	}
	second, err := d.CreateAssetSavedView(alice.ID, AssetSavedViewInput{
		Plane:     AssetPlaneExternal,
		Name:      "Recent services",
		QueryJSON: map[string]any{"type": "service", "sort": "last_seen", "visible_columns": []string{"service", "status"}},
		IsDefault: true,
	})
	if err != nil {
		t.Fatalf("create second default view: %v", err)
	}
	views, err := d.ListAssetSavedViews(alice.ID, AssetPlaneExternal)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 || views[0].ID != second.ID || !views[0].IsDefault {
		t.Fatalf("listed views = %+v", views)
	}
	for _, view := range views {
		if view.ID == first.ID && view.IsDefault {
			t.Fatal("previous default was not cleared")
		}
	}
	other, err := d.ListAssetSavedViews(bob.ID, AssetPlaneExternal)
	if err != nil || len(other) != 0 {
		t.Fatalf("other user views = %+v, %v", other, err)
	}
	if _, err := d.UpdateAssetSavedView(bob.ID, first.ID, AssetSavedViewPatch{Name: ptrString("stolen")}); !errors.Is(err, ErrAssetViewNotFound) {
		t.Fatalf("foreign update err = %v, want not found", err)
	}
	if err := d.DeleteAssetSavedView(bob.ID, first.ID); !errors.Is(err, ErrAssetViewNotFound) {
		t.Fatalf("foreign delete err = %v, want not found", err)
	}
	if _, err := d.CreateAssetSavedView(alice.ID, AssetSavedViewInput{
		Plane: AssetPlaneExternal, Name: "High priority", QueryJSON: map[string]any{},
	}); !errors.Is(err, ErrAssetViewNameConflict) {
		t.Fatalf("duplicate name err = %v, want conflict", err)
	}
	renamed := "Priority watchlist"
	patchQuery := map[string]any{"priority_band": "critical", "visible_columns": []string{"domain", "company"}}
	updated, err := d.UpdateAssetSavedView(alice.ID, first.ID, AssetSavedViewPatch{
		Name: &renamed, QueryJSON: &patchQuery, IsDefault: ptrBool(true),
	})
	if err != nil {
		t.Fatalf("update view: %v", err)
	}
	if updated.Name != renamed || !updated.IsDefault || updated.QueryJSON["priority_band"] != "critical" {
		t.Fatalf("updated view = %+v", updated)
	}
	var defaults int
	if err := d.QueryRow(`SELECT count(*) FROM asset_saved_views WHERE user_id=$1 AND plane='external' AND is_default`, alice.ID).Scan(&defaults); err != nil {
		t.Fatal(err)
	}
	if defaults != 1 {
		t.Fatalf("default view count = %d, want 1", defaults)
	}
	if _, err := d.UpdateAssetSavedView(alice.ID, first.ID, AssetSavedViewPatch{
		QueryJSON: &map[string]any{"not_allowed": true},
	}); !errors.Is(err, ErrAssetViewInvalidQuery) {
		t.Fatalf("invalid patch query err = %v", err)
	}
	if err := d.DeleteAssetSavedView(alice.ID, second.ID); err != nil {
		t.Fatalf("delete own view: %v", err)
	}

	for i := 0; i < maxAssetViewsPerPlane-1; i++ {
		if _, err := d.CreateAssetSavedView(alice.ID, AssetSavedViewInput{
			Plane:     AssetPlaneExternal,
			Name:      fmt.Sprintf("Bulk %02d", i),
			QueryJSON: map[string]any{},
		}); err != nil {
			t.Fatalf("bulk create %d: %v", i, err)
		}
	}
	if _, err := d.CreateAssetSavedView(alice.ID, AssetSavedViewInput{
		Plane: AssetPlaneExternal, Name: "Over cap", QueryJSON: map[string]any{},
	}); !errors.Is(err, ErrAssetViewLimit) {
		t.Fatalf("over-cap err = %v, want view_limit_reached", err)
	}

	cascadeUser := assetViewTestUser(t, d, "asset-view-cascade")
	if _, err := d.CreateAssetSavedView(cascadeUser.ID, AssetSavedViewInput{
		Plane: AssetPlaneCloud, Name: "Cascade", QueryJSON: map[string]any{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id=$1`, cascadeUser.ID); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := d.QueryRow(`SELECT count(*) FROM asset_saved_views WHERE user_id=$1`, cascadeUser.ID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("view rows after user delete = %d, want 0", remaining)
	}
}

func ptrString(value string) *string { return &value }
func ptrBool(value bool) *bool       { return &value }

func TestAssetPlaneStructuredFiltersUseRealColumns(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_plane_filters"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Plane Filters %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	insertHost := func(suffix, hostname, fqdn, os, workgroup, state, ip string, missing []string) int64 {
		t.Helper()
		key := fmt.Sprintf("%s-%s", hostname, suffix)
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, hostname)
		if _, err := d.Exec(`
			INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, fqdn,
				operating_system, join_state, workgroup_name, missing_fields)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::text[])`,
			ref, scope.ID, key, hostname, fqdn, os, state, workgroup, marshalStringArray(missing)); err != nil {
			t.Fatal(err)
		}
		if net.ParseIP(ip) != nil {
			if _, err := d.Exec(`
				INSERT INTO intranet_host_addresses(owner_scope_id, host_ref_id, ip_address)
				VALUES ($1,$2,$3::inet)`, scope.ID, ref, ip); err != nil {
				t.Fatal(err)
			}
		}
		return ref
	}
	windowsRef := insertHost("windows", "DC01", "dc01.corp.test", "Windows Server 2022", "CORP", "ad_domain", "10.40.0.10", []string{"owner", "dns"})
	linuxRef := insertHost("linux", "LAB01", "lab01.corp.test", "Ubuntu 24.04", "LAB", "workgroup", "10.40.0.20", nil)

	for name, tc := range map[string]struct {
		filter AssetPlaneFilter
		want   int64
	}{
		"operating system": {AssetPlaneFilter{OperatingSystem: "Windows Server 2022"}, windowsRef},
		"join state":       {AssetPlaneFilter{JoinState: "workgroup"}, linuxRef},
		"workgroup":        {AssetPlaneFilter{WorkgroupName: "corp"}, windowsRef},
		"hostname":         {AssetPlaneFilter{Hostname: "lab01"}, linuxRef},
		"fqdn":             {AssetPlaneFilter{FQDN: "DC01.CORP.TEST"}, windowsRef},
		"missing field":    {AssetPlaneFilter{MissingField: "dns"}, windowsRef},
		"exact ip":         {AssetPlaneFilter{IP: "10.40.0.10"}, windowsRef},
	} {
		t.Run(name, func(t *testing.T) {
			filter := tc.filter
			filter.Plane, filter.Owner, filter.Type = AssetPlaneIntranet, scope, "host"
			list, err := store.ListItems(filter)
			if err != nil {
				t.Fatalf("ListItems: %v", err)
			}
			if list.Total != 1 || len(list.Items) != 1 || list.Items[0].RefID != tc.want {
				t.Fatalf("filter result total=%d items=%+v, want ref %d", list.Total, list.Items, tc.want)
			}
		})
	}
	if _, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scope, TenantID: "tenant-1",
	}); !errors.Is(err, ErrAssetPlaneInvalidFilter) {
		t.Fatalf("cross-plane filter err = %v", err)
	}
	if _, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scope, IP: "not-an-ip",
	}); !errors.Is(err, ErrAssetPlaneInvalidFilter) {
		t.Fatalf("invalid IP filter err = %v", err)
	}

	tenantOne := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", fmt.Sprintf("tenant-one-%d", stamp), "Tenant One")
	if _, err := d.Exec(`
		INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name,
			service_provider, cloud_environment, sync_status)
		VALUES ($1,$2,'tenant-one','Tenant One','microsoft','global','ready')`,
		tenantOne, scope.ID); err != nil {
		t.Fatal(err)
	}
	tenantTwo := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", fmt.Sprintf("tenant-two-%d", stamp), "Tenant Two")
	if _, err := d.Exec(`
		INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name,
			service_provider, cloud_environment, sync_status)
		VALUES ($1,$2,'tenant-two','Tenant Two','microsoft','usgov','stale')`,
		tenantTwo, scope.ID); err != nil {
		t.Fatal(err)
	}
	identityRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "identity_principal", fmt.Sprintf("tenant-one-user-%d", stamp), "alice@tenant.test")
	if _, err := d.Exec(`
		INSERT INTO cloud_identities(ref_id, owner_scope_id, cloud_tenant_ref_id, object_id, identity_kind, upn, display_name)
		VALUES ($1,$2,$3,'user-1','user','alice@tenant.test','Alice')`,
		identityRef, scope.ID, tenantOne); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		filter AssetPlaneFilter
		want   int
	}{
		"tenant":            {AssetPlaneFilter{TenantID: "tenant-one"}, 2},
		"service provider":  {AssetPlaneFilter{ServiceProvider: "microsoft", CloudEnvironment: "usgov"}, 1},
		"ready environment": {AssetPlaneFilter{CloudEnvironment: "global", SyncStatus: "ready"}, 2},
		"stale tenant only": {AssetPlaneFilter{SyncStatus: "stale"}, 1},
		"joined identity":   {AssetPlaneFilter{TenantID: "tenant-one", Type: "identity_principal"}, 1},
		"nonjoined tenant":  {AssetPlaneFilter{TenantID: "tenant-two", Type: "identity_principal"}, 0},
	} {
		t.Run("cloud/"+name, func(t *testing.T) {
			filter := tc.filter
			filter.Plane, filter.Owner = AssetPlaneCloud, scope
			list, err := store.ListItems(filter)
			if err != nil {
				t.Fatalf("ListItems: %v", err)
			}
			if list.Total != tc.want {
				t.Fatalf("total = %d, want %d; items=%+v", list.Total, tc.want, list.Items)
			}
		})
	}
}
