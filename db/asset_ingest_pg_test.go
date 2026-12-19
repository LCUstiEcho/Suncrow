package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func newIngestTestCompany(t *testing.T, d *DB, suffix string) (int64, AssetOwnerScope, *AssetPlaneNetworkScope) {
	t.Helper()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s %d", suffix, stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Companies().DeleteCompanyWithAssets(companyID, true)
	})
	store := d.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := store.SaveNetworkScope(scope, 0, NetworkScopeInput{
		Name: fmt.Sprintf("%s LAN %d", suffix, stamp), CIDRs: []string{"10.77.0.0/24"}, Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	return companyID, scope, ns
}

func intranetHostIngestItem(clientID, ip, hostname, fqdn string) assetplane.IngestItem {
	return assetplane.IngestItem{
		ClientID: clientID, Kind: "host",
		Identifiers: map[string]any{"ip": ip, "hostname": hostname, "fqdn": fqdn},
		Fields:      map[string]any{"hostname": hostname, "fqdn": fqdn, "operating_system": "Linux"},
	}
}

func TestAssetIngestIntranetHostIdempotencyAndScope(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_ingest_intranet"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, ns := newIngestTestCompany(t, d, "Ingest Intranet")
	svc := d.AssetIngest()
	ctx := assetplane.IngestContext{
		SourceKind: "agent", SourceID: "agent-test-1", ActorKind: "agent", ActorID: "worker-1",
		Method: "observe", Now: time.Now().UTC(),
	}
	batch := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "ingest-intranet-host-1",
		Items: []assetplane.IngestItem{
			intranetHostIngestItem("h1", "10.77.0.10", "web01", "web01.corp.local"),
		},
	}
	first, err := svc.Ingest(context.Background(), ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Items[0].Status != assetplane.StatusCreated || first.Items[0].RefID <= 0 {
		t.Fatalf("unexpected first result: %+v", first)
	}
	refID := first.Items[0].RefID

	replay, err := svc.Ingest(context.Background(), ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || len(replay.Items) != 1 || replay.Items[0].RefID != refID {
		t.Fatalf("unexpected replay result: %+v", replay)
	}

	// Same identifiers with a different batch key must resolve to the same
	// canonical host rather than creating a duplicate.
	again := batch
	again.IdempotencyKey = "ingest-intranet-host-2"
	second, err := svc.Ingest(context.Background(), ctx, again)
	if err != nil {
		t.Fatal(err)
	}
	if second.Items[0].RefID != refID || second.Items[0].Status != assetplane.StatusUnchanged {
		t.Fatalf("second ingest = %+v, want unchanged ref %d", second.Items[0], refID)
	}
	var hostCount int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1 AND hostname='web01'`, scope.ID).
		Scan(&hostCount); err != nil {
		t.Fatal(err)
	}
	if hostCount != 1 {
		t.Fatalf("host count = %d, want 1", hostCount)
	}
	var identifierCount, claimCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_identifiers WHERE asset_ref_id=$1 AND status='active'`, refID).Scan(&identifierCount); err != nil {
		t.Fatal(err)
	}
	if identifierCount == 0 {
		t.Fatal("expected identifier bindings for ingested host")
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_field_claims WHERE asset_ref_id=$1 AND field_key='hostname'`, refID).Scan(&claimCount); err != nil {
		t.Fatal(err)
	}
	if claimCount == 0 {
		t.Fatal("expected field claim for hostname")
	}

	// Service linked to the host in the same batch.
	serviceBatch := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "ingest-intranet-service-1",
		Items: []assetplane.IngestItem{{
			ClientID: "s1", Kind: "service",
			Identifiers: map[string]any{"host_ref_id": refID, "port": 443, "transport": "tcp"},
			Fields:      map[string]any{"service_name": "https", "product": "nginx", "version": "1.25", "protocol": "tcp"},
		}},
	}
	svcRes, err := svc.Ingest(context.Background(), ctx, serviceBatch)
	if err != nil {
		t.Fatal(err)
	}
	if svcRes.Items[0].RefID <= 0 {
		t.Fatalf("service was not created: %+v", svcRes.Items[0])
	}
	var serviceCount int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_services WHERE owner_scope_id=$1 AND port=443`, scope.ID).Scan(&serviceCount); err != nil {
		t.Fatal(err)
	}
	if serviceCount != 1 {
		t.Fatalf("service count = %d, want 1", serviceCount)
	}

	// Cross-company authorization must fail without leaking the other company.
	companyBID, _, _ := newIngestTestCompany(t, d, "Ingest Intranet B")
	restricted := ctx
	restricted.RestrictByCompanies = true
	restricted.AllowedCompanies = []int64{companyID}
	cross := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyBID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "cross-company",
		Items: []assetplane.IngestItem{intranetHostIngestItem("h2", "10.77.0.11", "evil", "evil.corp.local")},
	}
	if _, err := svc.Ingest(context.Background(), restricted, cross); !assetplane.IsIngestError(err, "forbidden_company") {
		t.Fatalf("cross-company ingest error = %v, want forbidden_company", err)
	}
}

func TestAssetIngestCloudTenantIsolationAndCandidates(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_ingest_cloud"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, _ := newIngestTestCompany(t, d, "Ingest Cloud")
	svc := d.AssetIngest()
	ctx := assetplane.IngestContext{
		SourceKind: "agent", SourceID: "agent-cloud-1", ActorKind: "agent", ActorID: "worker-1",
		Method: "observe", Now: time.Now().UTC(),
	}
	tenantA := "11111111-1111-1111-1111-111111111111"
	tenantB := "22222222-2222-2222-2222-222222222222"
	tenantBatch := assetplane.IngestBatch{
		Plane: assetplane.PlaneCloud, CompanyID: companyID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "cloud-tenants",
		Items: []assetplane.IngestItem{
			{ClientID: "t1", Kind: "aad_tenant", Identifiers: map[string]any{"tenant_id": tenantA}, Fields: map[string]any{"display_name": "Tenant A"}},
			{ClientID: "t2", Kind: "aad_tenant", Identifiers: map[string]any{"tenant_id": tenantB}, Fields: map[string]any{"display_name": "Tenant B"}},
		},
	}
	res, err := svc.Ingest(context.Background(), ctx, tenantBatch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts[assetplane.StatusCreated] != 2 {
		t.Fatalf("tenant ingest counts = %+v", res.Counts)
	}

	appID := "33333333-3333-3333-3333-333333333333"
	appBatch := assetplane.IngestBatch{
		Plane: assetplane.PlaneCloud, CompanyID: companyID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "cloud-apps",
		Items: []assetplane.IngestItem{
			{ClientID: "a1", Kind: "app_sp", Identifiers: map[string]any{"tenant_id": tenantA, "app_id": appID},
				Fields: map[string]any{"display_name": "App A"}},
			{ClientID: "a2", Kind: "app_sp", Identifiers: map[string]any{"tenant_id": tenantB, "app_id": appID},
				Fields: map[string]any{"display_name": "App B"}},
		},
	}
	appRes, err := svc.Ingest(context.Background(), ctx, appBatch)
	if err != nil {
		t.Fatal(err)
	}
	if len(appRes.Items) != 2 || appRes.Items[0].RefID <= 0 || appRes.Items[1].RefID <= 0 {
		t.Fatalf("app ingest = %+v", appRes.Items)
	}
	if appRes.Items[0].RefID == appRes.Items[1].RefID {
		t.Fatal("same app_id across tenants must not merge")
	}

	// Missing object_id becomes a candidate, not a canonical identity.
	candBatch := assetplane.IngestBatch{
		Plane: assetplane.PlaneCloud, CompanyID: companyID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "cloud-candidate",
		Items: []assetplane.IngestItem{{
			ClientID: "c1", Kind: "identity_principal",
			Identifiers: map[string]any{"tenant_id": tenantA},
			Fields:      map[string]any{"upn": "alice@example.com", "display_name": "Alice"},
		}},
	}
	candRes, err := svc.Ingest(context.Background(), ctx, candBatch)
	if err != nil {
		t.Fatal(err)
	}
	if candRes.Items[0].Status != assetplane.StatusCandidate || candRes.Items[0].CandidateID <= 0 {
		t.Fatalf("candidate ingest = %+v", candRes.Items[0])
	}
	candidates, total, err := svc.ListCandidates(context.Background(), AssetCandidateFilter{
		OwnerScopeID: scope.ID, Plane: assetplane.PlaneCloud, State: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(candidates) != 1 {
		t.Fatalf("candidates total=%d len=%d", total, len(candidates))
	}
	rejected, _, err := svc.ResolveCandidate(context.Background(), scope.ID, assetplane.PlaneCloud,
		candidates[0].ID, "reject", 0, "tester", "duplicate of an existing host")
	if err != nil {
		t.Fatal(err)
	}
	if rejected.State != "rejected" {
		t.Fatalf("candidate state = %q", rejected.State)
	}
	if rejected.ResolutionReason != "duplicate of an existing host" || rejected.ResolvedBy != "tester" || rejected.ResolvedAt == nil {
		t.Fatalf("candidate resolution metadata = %+v", rejected)
	}
}

func TestAssetIngestSnapshotChunksAndStale(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_ingest_snapshot"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, ns := newIngestTestCompany(t, d, "Ingest Snapshot")
	svc := d.AssetIngest()
	now := time.Now().UTC()
	initialCtx := assetplane.IngestContext{
		SourceKind: "agent", SourceID: "snapshot-agent", ActorKind: "agent", ActorID: "worker-1",
		Method: "snapshot", Now: now.Add(-time.Minute),
	}
	ctx := assetplane.IngestContext{
		SourceKind: "agent", SourceID: "snapshot-agent", ActorKind: "agent", ActorID: "worker-1",
		Method: "snapshot", Now: now,
	}
	initial := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "snapshot-initial",
		Items: []assetplane.IngestItem{
			intranetHostIngestItem("a", "10.77.0.20", "host-a", "host-a.corp.local"),
			intranetHostIngestItem("b", "10.77.0.21", "host-b", "host-b.corp.local"),
		},
	}
	if _, err := svc.Ingest(context.Background(), initialCtx, initial); err != nil {
		t.Fatal(err)
	}
	started := now.Add(-time.Second)
	chunk0 := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeFullSnapshot,
		Snapshot: &assetplane.SnapshotRef{
			Key: "snap-1", ChunkIndex: 0, ChunkCount: 2, StaleKinds: []string{"host"}, StartedAt: &started,
		},
		Items: []assetplane.IngestItem{intranetHostIngestItem("a", "10.77.0.20", "host-a", "host-a.corp.local")},
	}
	res0, err := svc.Ingest(context.Background(), ctx, chunk0)
	if err != nil {
		t.Fatal(err)
	}
	snapshotID := res0.SnapshotID
	if snapshotID <= 0 {
		t.Fatal("snapshot id was not allocated")
	}
	if _, err := svc.FinalizeSnapshot(context.Background(), scope.ID, snapshotID, assetplane.PlaneIntranet); !assetplane.IsIngestError(err, "snapshot_incomplete") {
		t.Fatalf("finalize with missing chunk = %v, want snapshot_incomplete", err)
	}
	chunk1 := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeFullSnapshot,
		Snapshot: &assetplane.SnapshotRef{
			Key: "snap-1", ChunkIndex: 1, ChunkCount: 2, Final: true, StaleKinds: []string{"host"}, StartedAt: &started,
		},
		Items: []assetplane.IngestItem{},
	}
	if _, err := svc.Ingest(context.Background(), ctx, chunk1); err != nil {
		t.Fatal(err)
	}
	var statusA, statusB string
	if err := d.QueryRow(`SELECT h.status FROM intranet_hosts h WHERE h.owner_scope_id=$1 AND h.hostname='host-a'`, scope.ID).Scan(&statusA); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT h.status FROM intranet_hosts h WHERE h.owner_scope_id=$1 AND h.hostname='host-b'`, scope.ID).Scan(&statusB); err != nil {
		t.Fatal(err)
	}
	if statusA != "active" || statusB != "stale" {
		t.Fatalf("host statuses after finalize: a=%q b=%q, want active/stale", statusA, statusB)
	}

	// An aborted snapshot never settles stale.
	abortBatch := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeFullSnapshot,
		Snapshot: &assetplane.SnapshotRef{
			Key: "snap-abort", ChunkIndex: 0, ChunkCount: 2, StaleKinds: []string{"host"}, StartedAt: &started,
		},
		Items: []assetplane.IngestItem{},
	}
	abortRes, err := svc.Ingest(context.Background(), ctx, abortBatch)
	if err != nil {
		t.Fatal(err)
	}
	aborted, err := svc.AbortSnapshot(context.Background(), scope.ID, abortRes.SnapshotID, assetplane.PlaneIntranet)
	if err != nil {
		t.Fatal(err)
	}
	if aborted["status"] != "aborted" {
		t.Fatalf("abort result = %+v", aborted)
	}
	if err := d.QueryRow(`SELECT h.status FROM intranet_hosts h WHERE h.owner_scope_id=$1 AND h.hostname='host-b'`, scope.ID).Scan(&statusB); err != nil {
		t.Fatal(err)
	}
	if statusB != "stale" {
		t.Fatalf("aborted snapshot changed stale state to %q", statusB)
	}
}

func TestConnectorMetadataIdentifiersClaimsAndSnapshot(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_ingest_connectors"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	_, scope, _ := newIngestTestCompany(t, d, "Connector Metadata")
	started := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	src := assetplane.SourceRuntime{ID: 71, SourceKind: "ad_directory"}
	snap := &assetplane.ADSnapshot{
		Full: true, Complete: true, StartedAt: started,
		Forest: &assetplane.ADForest{RootDomain: "corp.test", Name: "CORP", SID: "S-1-5-21-10-20-30"},
		Domains: []assetplane.ADDomain{{
			FQDN: "corp.test", NetBIOS: "CORP", SID: "S-1-5-21-10-20-30", ForestRootDomain: "corp.test",
		}},
		Computers: []assetplane.ADComputer{{
			ObjectGUID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
			ObjectSID:  "S-1-5-21-10-20-30-1001",
			Hostname:   "DC01", FQDN: "dc01.corp.test", DomainFQDN: "corp.test",
		}},
	}
	svc := d.AssetIngest()
	result, err := svc.ApplyADSnapshot(scope.ID, src, snap)
	if err != nil {
		t.Fatal(err)
	}
	if result.Counts["host"] == 0 {
		t.Fatalf("AD snapshot host count = %+v", result.Counts)
	}
	var hostRefID int64
	if err := d.QueryRow(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND lower(fqdn)='dc01.corp.test'`, scope.ID).Scan(&hostRefID); err != nil {
		t.Fatal(err)
	}
	var identifierCount, claimCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_identifiers WHERE asset_ref_id=$1 AND namespace IN ('ad_object_guid','ad_sid')`, hostRefID).Scan(&identifierCount); err != nil {
		t.Fatal(err)
	}
	if identifierCount < 2 {
		var extra, refKind string
		var allIDs, snapCount, claimCount int
		_ = d.QueryRow(`SELECT extra::text FROM intranet_hosts WHERE ref_id=$1`, hostRefID).Scan(&extra)
		_ = d.QueryRow(`SELECT kind FROM asset_refs WHERE id=$1`, hostRefID).Scan(&refKind)
		_ = d.QueryRow(`SELECT count(*) FROM asset_identifiers WHERE owner_scope_id=$1`, scope.ID).Scan(&allIDs)
		_ = d.QueryRow(`SELECT count(*) FROM asset_ingest_snapshots WHERE owner_scope_id=$1`, scope.ID).Scan(&snapCount)
		_ = d.QueryRow(`SELECT count(*) FROM asset_field_claims WHERE owner_scope_id=$1`, scope.ID).Scan(&claimCount)
		t.Fatalf("AD host stable identifiers = %d, want >=2; refKind=%q extra=%s scope_identifiers=%d snapshots=%d claims=%d", identifierCount, refKind, extra, allIDs, snapCount, claimCount)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_field_claims WHERE asset_ref_id=$1 AND source_kind='ad_directory' AND priority=90`, hostRefID).Scan(&claimCount); err != nil {
		t.Fatal(err)
	}
	if claimCount == 0 {
		t.Fatal("expected connector field claims with priority 90")
	}
	var snapshotStatus string
	var staleKinds string
	if err := d.QueryRow(`
SELECT status, array_to_json(stale_kinds)::text FROM asset_ingest_snapshots
WHERE owner_scope_id=$1 AND source_kind='ad_directory' ORDER BY id DESC LIMIT 1`, scope.ID).Scan(&snapshotStatus, &staleKinds); err != nil {
		t.Fatal(err)
	}
	if snapshotStatus != "completed" || !strings.Contains(staleKinds, "host") {
		t.Fatalf("connector snapshot status=%q stale_kinds=%s", snapshotStatus, staleKinds)
	}
	snapshots, err := svc.ListConnectorSnapshots(scope.ID, assetplane.PlaneIntranet, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshots) == 0 || snapshots[0].Status != "completed" {
		t.Fatalf("ListConnectorSnapshots = %+v", snapshots)
	}
}

func TestScanImportIntranetAndDuplicateAudit(t *testing.T) {
	d, err := Open(scratchDSN(t, "scan_import_intranet"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, ns := newIngestTestCompany(t, d, "Scan Import Intranet")
	xml := `<nmaprun><host><status state="up"/><address addr="10.77.0.31" addrtype="ipv4"/>` +
		`<hostnames><hostname name="intra01.corp.local" type="PTR"/></hostnames>` +
		`<ports><port protocol="tcp" portid="22"><state state="open"/><service name="ssh" product="OpenSSH" version="9.6"/></port></ports></host></nmaprun>`
	item, duplicate, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "nmap-xml", Filename: "nmap.xml",
		Content: []byte(xml), CreatedBy: "tester",
		AssetPlane: assetplane.PlaneIntranet, NetworkScopeID: ns.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if duplicate {
		t.Fatal("first intranet import reported duplicate")
	}
	if item.Status != scanImportStatusCompleted || item.AssetsCount == 0 {
		t.Fatalf("intranet import = %+v", item)
	}
	var hostCount, serviceCount int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1 AND '10.77.0.31' = ANY(ip_addresses)`, scope.ID).Scan(&hostCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM intranet_services WHERE owner_scope_id=$1 AND port=22`, scope.ID).Scan(&serviceCount); err != nil {
		t.Fatal(err)
	}
	if hostCount != 1 || serviceCount != 1 {
		t.Fatalf("intranet import host=%d service=%d, want 1/1", hostCount, serviceCount)
	}
	// Audit ordinals are unique and records point at the created refs.
	var distinctOrdinals, auditRows, linkedRows int
	if err := d.QueryRow(`
SELECT count(DISTINCT ordinal), count(*),
       count(*) FILTER (WHERE asset_ref_id IS NOT NULL)
FROM scan_import_items WHERE import_id=$1`, item.ID).Scan(&distinctOrdinals, &auditRows, &linkedRows); err != nil {
		t.Fatal(err)
	}
	if distinctOrdinals != auditRows || auditRows == 0 || linkedRows == 0 {
		t.Fatalf("audit rows=%d distinct_ordinals=%d linked=%d", auditRows, distinctOrdinals, linkedRows)
	}
	again, duplicate, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "nmap-xml", Filename: "nmap.xml",
		Content: []byte(xml), CreatedBy: "tester",
		AssetPlane: assetplane.PlaneIntranet, NetworkScopeID: ns.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !duplicate || again.ID != item.ID {
		t.Fatalf("duplicate intranet import = %+v duplicate=%v", again, duplicate)
	}

	// Cloud is not supported by scanner-output import.
	if _, _, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "nmap-xml", Filename: "nmap.xml",
		Content: []byte(xml), CreatedBy: "tester", AssetPlane: assetplane.PlaneCloud,
	}); !strings.Contains(err.Error(), "asset_plane") {
		t.Fatalf("cloud scan import error = %v", err)
	}
}

func TestAssetIngestContinueReboundsPerItemError(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_ingest_continue"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	companyID, scope, ns := newIngestTestCompany(t, d, "Ingest Continue")
	svc := d.AssetIngest()
	ctx := assetplane.IngestContext{
		SourceKind: "agent", SourceID: "agent-continue-1", ActorKind: "agent", ActorID: "worker-1",
		Method: "observe", Now: time.Now().UTC(),
	}
	batch := assetplane.IngestBatch{
		Plane: assetplane.PlaneIntranet, CompanyID: companyID, NetworkScopeID: ns.ID,
		Mode: assetplane.ModeObservation, IdempotencyKey: "continue-per-item-error",
		OnError: assetplane.OnErrorContinue,
		Items: []assetplane.IngestItem{
			{
				ClientID: "bad-service", Kind: "service",
				Identifiers: map[string]any{"host_ref_id": int64(999999999), "port": 443, "transport": "tcp"},
				Fields:      map[string]any{"service_name": "https"},
			},
			intranetHostIngestItem("good-host", "10.77.0.40", "continue01", "continue01.corp.local"),
		},
	}
	result, err := svc.Ingest(context.Background(), ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("item results = %+v", result.Items)
	}
	if result.Items[0].Status != assetplane.StatusRejected {
		t.Fatalf("invalid service status = %q, want rejected", result.Items[0].Status)
	}
	if result.Items[1].Status != assetplane.StatusCreated || result.Items[1].RefID <= 0 {
		t.Fatalf("valid host result = %+v, want created ref", result.Items[1])
	}
	var hostCount int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1 AND hostname='continue01'`, scope.ID).
		Scan(&hostCount); err != nil {
		t.Fatal(err)
	}
	if hostCount != 1 {
		t.Fatalf("continued host count = %d, want 1", hostCount)
	}
}
