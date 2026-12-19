package db

import (
	"fmt"
	"testing"
	"time"
)

func analyticsTestRef(t *testing.T, d *DB, scopeID int64, plane, kind, key string, firstSeen time.Time) int64 {
	t.Helper()
	var id int64
	if err := d.QueryRow(`INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$4,$5,$5) RETURNING id`, scopeID, plane, kind, key, firstSeen).Scan(&id); err != nil {
		t.Fatalf("insert %s ref %s: %v", plane, key, err)
	}
	return id
}

func findSourceMixItem(items []CompanyAssetSourceItem, kind string) int {
	for _, item := range items {
		if item.SourceKind == kind {
			return item.Count
		}
	}
	return -1
}

func TestCompanyAssetAnalyticsGrowthUTCWindowAndExclusions(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_analytics_growth"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "analytics-growth")
	_, otherScope := mergeTestCompany(t, d, "analytics-growth-other")
	store := d.Assets()

	var today, tenDaysAgo string
	if err := d.QueryRow(`SELECT to_char((now() AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'),
       to_char(((now() AT TIME ZONE 'UTC')::date - 10), 'YYYY-MM-DD')`).Scan(&today, &tenDaysAgo); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	setFirstSeen := func(id int64, offset string) {
		t.Helper()
		if _, err := d.Exec(`UPDATE asset_refs SET first_seen = now() - $2::interval, last_seen = now() - $2::interval WHERE id = $1`, id, offset); err != nil {
			t.Fatalf("set first_seen %s: %v", offset, err)
		}
	}

	// In-window refs in each domain.
	setFirstSeen(analyticsTestRef(t, d, scope.ID, AssetPlaneExternal, "domain", "today.external.test", now), "0 seconds")
	setFirstSeen(analyticsTestRef(t, d, scope.ID, AssetPlaneExternal, "domain", "yesterday.external.test", now), "1 day")
	setFirstSeen(analyticsTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "two-days-intranet", now), "2 days")
	setFirstSeen(analyticsTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", "ten-days-cloud", now), "10 days")

	// Archived and merged refs must not count.
	archivedID := analyticsTestRef(t, d, scope.ID, AssetPlaneExternal, "domain", "archived.external.test", now)
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at = now() WHERE id = $1`, archivedID); err != nil {
		t.Fatal(err)
	}
	mergedID := analyticsTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "merged-intranet", now)
	// merged_into_ref_id is an asset_refs FK; point at any live ref in the same scope.
	var mergeTarget int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE owner_scope_id=$1 AND id <> $2 AND merged_into_ref_id IS NULL LIMIT 1`, scope.ID, mergedID).Scan(&mergeTarget); err != nil {
		t.Fatalf("pick merge target: %v", err)
	}
	if _, err := d.Exec(`UPDATE asset_refs SET merged_into_ref_id = $1 WHERE id = $2`, mergeTarget, mergedID); err != nil {
		t.Fatalf("mark ref merged: %v", err)
	}
	// Another company's refs must not count.
	analyticsTestRef(t, d, otherScope.ID, AssetPlaneExternal, "domain", "other-company.external.test", now)

	seven, err := store.CompanyAssetAnalytics(companyID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if seven.Timezone != "UTC" || seven.Days != 7 || seven.CompanyID != companyID {
		t.Fatalf("header = %+v", seven)
	}
	if len(seven.Growth.ByDay) != 3 {
		t.Fatalf("7d by_day = %+v, want 3 buckets", seven.Growth.ByDay)
	}
	var todayBucket *CompanyAssetGrowthDay
	for i := range seven.Growth.ByDay {
		if seven.Growth.ByDay[i].Date == today {
			todayBucket = &seven.Growth.ByDay[i]
		}
	}
	if todayBucket == nil || todayBucket.Total != 1 || todayBucket.External != 1 {
		t.Fatalf("today bucket = %+v, want date=%s external=1", todayBucket, today)
	}
	if seven.Growth.Totals.External != 2 || seven.Growth.Totals.Intranet != 1 ||
		seven.Growth.Totals.Cloud != 0 || seven.Growth.Totals.Total != 3 {
		t.Fatalf("7d totals = %+v, want external=2 intranet=1 cloud=0 total=3", seven.Growth.Totals)
	}

	thirty, err := store.CompanyAssetAnalytics(companyID, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(thirty.Growth.ByDay) != 4 {
		t.Fatalf("30d by_day = %+v, want 4 buckets", thirty.Growth.ByDay)
	}
	if thirty.Growth.Totals.External != 2 || thirty.Growth.Totals.Intranet != 1 ||
		thirty.Growth.Totals.Cloud != 1 || thirty.Growth.Totals.Total != 4 {
		t.Fatalf("30d totals = %+v, want external=2 intranet=1 cloud=1 total=4", thirty.Growth.Totals)
	}
	if got := thirty.Growth.ByDay[0]; got.Date != tenDaysAgo || got.Cloud != 1 || got.Total != 1 {
		t.Fatalf("30d first bucket ascending = %+v, want oldest day %s with cloud=1", got, tenDaysAgo)
	}

	ninety, err := store.CompanyAssetAnalytics(companyID, 90)
	if err != nil {
		t.Fatal(err)
	}
	if ninety.Growth.Totals != thirty.Growth.Totals {
		t.Fatalf("90d totals = %+v, want same as 30d %+v", ninety.Growth.Totals, thirty.Growth.Totals)
	}
	if _, err := store.CompanyAssetAnalytics(companyID, 14); err == nil {
		t.Fatal("expected invalid days to fail")
	}
}

func TestCompanyAssetAnalyticsSourceMix(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_analytics_source_mix"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "analytics-source-mix")
	otherCompanyID, _ := mergeTestCompany(t, d, "analytics-source-mix-other")
	store := d.Assets()

	insertAsset := func(company int64, domain string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id) VALUES ('subdomain', $1, $1, $2) RETURNING id`,
			domain, company).Scan(&id); err != nil {
			t.Fatalf("insert asset %s: %v", domain, err)
		}
		return id
	}
	provenance := func(assetID int64, sourceKind string) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO asset_provenance(asset_id, source_kind, source_ref) VALUES ($1,$2,$2)`, assetID, sourceKind); err != nil {
			t.Fatalf("insert provenance %s: %v", sourceKind, err)
		}
	}
	root := fmt.Sprintf("mix-%d.test", time.Now().UnixNano())
	a1 := insertAsset(companyID, "a1."+root)
	a2 := insertAsset(companyID, "a2."+root)
	provenance(a1, "fofa")
	provenance(a1, "scan")
	provenance(a2, "fofa")

	// Archived external asset is excluded from source mix.
	archivedAsset := insertAsset(companyID, "archived."+root)
	provenance(archivedAsset, "fofa")
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at = now() WHERE plane='external' AND local_id=$1 AND kind='subdomain'`, archivedAsset); err != nil {
		t.Fatal(err)
	}
	// Another company's asset is excluded.
	foreign := insertAsset(otherCompanyID, "foreign."+root)
	provenance(foreign, "scan")

	// Intranet host refs with observations.
	intranetHost := func(key string) int64 {
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, key)
		if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, missing_fields)
VALUES ($1,$2,$3,$3,'{}'::text[])`, ref, scope.ID, key); err != nil {
			t.Fatalf("insert host %s: %v", key, err)
		}
		return ref
	}
	obs := func(ref int64, kind, sourceID string) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id) VALUES ($1,$2,$3,$4)`,
			scope.ID, ref, kind, sourceID); err != nil {
			t.Fatalf("insert observation %s: %v", kind, err)
		}
	}
	h1 := intranetHost("mix-host-1")
	h2 := intranetHost("mix-host-2")
	obs(h1, "agent", "agent-1")
	obs(h1, "manual", "manual-1")
	obs(h2, "agent", "agent-2")

	// Cloud tenant ref with observations.
	cloudRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", "mix-tenant", "Mix Tenant")
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, sync_status)
VALUES ($1,$2,$3,$4,'ready')`, cloudRef, scope.ID, "tenant-mix", "Mix Tenant"); err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	obs(cloudRef, "agent", "agent-cloud")
	obs(cloudRef, "agent", "agent-cloud-2")

	result, err := store.CompanyAssetAnalytics(companyID, 30)
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceMix.External.SourceTable != "asset_provenance" {
		t.Fatalf("external source_table = %q", result.SourceMix.External.SourceTable)
	}
	if result.SourceMix.Intranet.SourceTable != "asset_observations" || result.SourceMix.Cloud.SourceTable != "asset_observations" {
		t.Fatalf("plane source_table = %q / %q", result.SourceMix.Intranet.SourceTable, result.SourceMix.Cloud.SourceTable)
	}
	if got := findSourceMixItem(result.SourceMix.External.Items, "fofa"); got != 2 {
		t.Fatalf("external fofa count = %d, items=%+v", got, result.SourceMix.External.Items)
	}
	if got := findSourceMixItem(result.SourceMix.External.Items, "scan"); got != 1 {
		t.Fatalf("external scan count = %d, items=%+v", got, result.SourceMix.External.Items)
	}
	if len(result.SourceMix.External.Items) != 2 {
		t.Fatalf("external source items = %+v, want 2 entries", result.SourceMix.External.Items)
	}
	if got := findSourceMixItem(result.SourceMix.Intranet.Items, "agent"); got != 2 {
		t.Fatalf("intranet agent count = %d, items=%+v", got, result.SourceMix.Intranet.Items)
	}
	if got := findSourceMixItem(result.SourceMix.Intranet.Items, "manual"); got != 1 {
		t.Fatalf("intranet manual count = %d, items=%+v", got, result.SourceMix.Intranet.Items)
	}
	if got := findSourceMixItem(result.SourceMix.Cloud.Items, "agent"); got != 1 {
		t.Fatalf("cloud agent count = %d, items=%+v", got, result.SourceMix.Cloud.Items)
	}
}

func TestCompanyAssetAnalyticsCoverage(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_analytics_coverage"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "analytics-coverage")
	store := d.Assets()

	root := fmt.Sprintf("cov-%d.test", time.Now().UnixNano())
	oldest := time.Now().UTC().Add(-2 * time.Hour)
	newest := time.Now().UTC().Add(-1 * time.Hour)

	jobID, runID := createScanDiffFixture(t, d, fmt.Sprintf("analytics-cov-%d", time.Now().UnixNano()))
	var workItemID int64
	if err := d.QueryRow(`SELECT id FROM scan_work_items WHERE job_id=$1 LIMIT 1`, jobID).Scan(&workItemID); err != nil {
		t.Fatal(err)
	}
	var screenshotID int64
	if err := d.QueryRow(`INSERT INTO scan_artifacts(job_id,run_id,work_item_id,kind,filename,content_type,size_bytes,sha256,storage_path)
VALUES ($1,$2,$3,'screenshot','cov.png','image/png',64,$4,'/tmp/cov.png') RETURNING id`,
		jobID, runID, workItemID, "analytics-cov-"+root).Scan(&screenshotID); err != nil {
		t.Fatal(err)
	}

	var suspiciousID, okID int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, quality, screenshot_artifact_id)
VALUES ('service', $1, $1, $2, 'suspicious', $3) RETURNING id`, "suspicious."+root, companyID, screenshotID).Scan(&suspiciousID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('service', $1, $1, $2, 'ok') RETURNING id`, "ok."+root, companyID).Scan(&okID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_http_details(asset_id, url, status_code) VALUES ($1, 'https://suspicious', 200)`, suspiciousID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_certificates(asset_id, fingerprint_sha256) VALUES ($1, $2)`, suspiciousID, "fp-"+root); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_provenance(asset_id, source_kind, source_ref, retrieved_at) VALUES ($1,'fofa','r1',$2)`, suspiciousID, oldest); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_provenance(asset_id, source_kind, source_ref, retrieved_at) VALUES ($1,'scan','r2',$2)`, okID, newest); err != nil {
		t.Fatal(err)
	}
	// Archived asset must not count towards coverage.
	var archivedID int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('service', $1, $1, $2, 'suspicious') RETURNING id`, "archived."+root, companyID).Scan(&archivedID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at = now() WHERE plane='external' AND local_id=$1 AND kind='service'`, archivedID); err != nil {
		t.Fatal(err)
	}

	// Intranet: one complete host + one app missing fields with a screenshot.
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "cov-host", "COV-HOST")
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, missing_fields)
VALUES ($1,$2,'cov-host','COV-HOST','{}'::text[])`, hostRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	appRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "app", "cov-app", "COV-APP")
	if _, err := d.Exec(`INSERT INTO intranet_apps(ref_id, owner_scope_id, app_key, name, url, missing_fields, screenshot_artifact_id)
VALUES ($1,$2,'cov-app','COV-APP','https://cov-app','{url}'::text[],$3)`, appRef, scope.ID, screenshotID); err != nil {
		t.Fatal(err)
	}
	obs := func(ref int64, seen time.Time) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id, last_seen) VALUES ($1,$2,'agent',$3,$4)`,
			scope.ID, ref, fmt.Sprintf("cov-%d", ref), seen); err != nil {
			t.Fatalf("insert observation: %v", err)
		}
	}
	obs(hostRef, oldest)
	obs(appRef, newest)

	// Cloud: one tenant with a recent observation.
	tenantRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", "cov-tenant", "Cov Tenant")
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, sync_status)
VALUES ($1,$2,'cov-tenant','Cov Tenant','ready')`, tenantRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	obs(tenantRef, newest)

	result, err := store.CompanyAssetAnalytics(companyID, 30)
	if err != nil {
		t.Fatal(err)
	}

	ext := result.Coverage.External
	if ext.GapBasis != "quality_suspicious" || ext.ObservationTimeSource != "asset_provenance.retrieved_at" {
		t.Fatalf("external basis = %+v", ext)
	}
	if ext.Total != 2 || ext.GapCount != 1 || ext.GapRatio == nil || *ext.GapRatio != 0.5 {
		t.Fatalf("external coverage = %+v, want total=2 gap=1 ratio=0.5", ext)
	}
	if ext.ScreenshotCovered == nil || *ext.ScreenshotCovered != 1 || ext.ScreenshotTotal == nil || *ext.ScreenshotTotal != 2 || ext.ScreenshotRatio == nil || *ext.ScreenshotRatio != 0.5 {
		t.Fatalf("external screenshot = %+v", ext)
	}
	if ext.HTTPCovered == nil || *ext.HTTPCovered != 1 || ext.TLSCovered == nil || *ext.TLSCovered != 1 {
		t.Fatalf("external http/tls = %+v", ext)
	}
	if ext.LastObservedAt == nil || ext.LastObservedAt.Sub(newest).Abs() > time.Second {
		t.Fatalf("external last_observed_at = %v, want ~%v", ext.LastObservedAt, newest)
	}

	in := result.Coverage.Intranet
	if in.GapBasis != "has_missing" || in.ObservationTimeSource != "asset_observations.last_seen" {
		t.Fatalf("intranet basis = %+v", in)
	}
	if in.Total != 2 || in.GapCount != 1 || in.GapRatio == nil || *in.GapRatio != 0.5 {
		t.Fatalf("intranet coverage = %+v, want total=2 gap=1 ratio=0.5", in)
	}
	if in.ScreenshotCovered == nil || *in.ScreenshotCovered != 1 || in.ScreenshotTotal == nil || *in.ScreenshotTotal != 1 || in.ScreenshotRatio == nil || *in.ScreenshotRatio != 1 {
		t.Fatalf("intranet screenshot = %+v", in)
	}
	if in.LastObservedAt == nil || in.LastObservedAt.Sub(newest).Abs() > time.Second {
		t.Fatalf("intranet last_observed_at = %v, want ~%v", in.LastObservedAt, newest)
	}

	cloud := result.Coverage.Cloud
	if cloud.Total != 1 || cloud.GapCount != 0 || cloud.GapRatio == nil || *cloud.GapRatio != 0 {
		t.Fatalf("cloud coverage = %+v, want total=1 gap=0", cloud)
	}
	if cloud.ScreenshotCovered != nil {
		t.Fatalf("cloud screenshot should be omitted, got %v", *cloud.ScreenshotCovered)
	}
	if cloud.LastObservedAt == nil || cloud.LastObservedAt.Sub(newest).Abs() > time.Second {
		t.Fatalf("cloud last_observed_at = %v, want ~%v", cloud.LastObservedAt, newest)
	}
}

