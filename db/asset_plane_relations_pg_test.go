package db

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func TestAssetPlaneRelationScopeIsolationAndDirection(t *testing.T) {
	d, err := Open(scratchDSN(t, "relation_scope_isolation"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scopeA, _ := newADPlaneTestScope(t, d, "Rel A")
	_, scopeB, _ := newADPlaneTestScope(t, d, "Rel B")

	makeHost := func(scopeID int64, key, name string) int64 {
		t.Helper()
		refID := assetPlaneTestRef(t, d, scopeID, AssetPlaneIntranet, "host", key, name)
		if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,$4,'workgroup')`, refID, scopeID, key, name); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	hostA := makeHost(scopeA.ID, "rel-host-a", "HOSTA")
	hostB := makeHost(scopeA.ID, "rel-host-b", "HOSTB")
	hostC := makeHost(scopeB.ID, "rel-host-c", "HOSTC")
	hostD := makeHost(scopeB.ID, "rel-host-d", "HOSTD")

	insertRelation := func(ownerScopeID, fromRef, toRef int64, sourceID string) {
		t.Helper()
		if _, err := d.Exec(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, direction,
                            confidence, state, source_kind, source_id, evidence)
VALUES ($1,$2,$3,'corresponds_to','directed',0.9,'observed','manual',$4,'{}'::jsonb)`,
			ownerScopeID, fromRef, toRef, sourceID); err != nil {
			t.Fatal(err)
		}
	}
	insertRelation(scopeA.ID, hostA, hostB, "same-scope-out")
	insertRelation(scopeA.ID, hostB, hostA, "same-scope-in")
	// Deliberately invalid cross-owner edge: it must not be visible.
	insertRelation(scopeA.ID, hostA, hostC, "cross-scope-other")
	insertRelation(scopeB.ID, hostC, hostA, "cross-scope-owner")
	insertRelation(scopeB.ID, hostC, hostD, "scope-b-valid")

	detailA, err := store.Detail(AssetPlaneIntranet, scopeA, hostA)
	if err != nil {
		t.Fatalf("detail host A: %v", err)
	}
	if len(detailA.Relations) != 2 {
		t.Fatalf("host A relations=%d, want 2: %+v", len(detailA.Relations), detailA.Relations)
	}
	roles := map[string]string{}
	for _, relation := range detailA.Relations {
		if relation.OtherRefID == hostC {
			t.Fatalf("cross-scope relation leaked: %+v", relation)
		}
		roles[relation.SourceID] = relation.EndpointRole
	}
	if roles["same-scope-out"] != "outgoing" || roles["same-scope-in"] != "incoming" {
		t.Fatalf("relation roles=%v", roles)
	}

	detailC, err := store.Detail(AssetPlaneIntranet, scopeB, hostC)
	if err != nil {
		t.Fatalf("detail host C: %v", err)
	}
	if len(detailC.Relations) != 1 || detailC.Relations[0].OtherRefID != hostD {
		t.Fatalf("host C relations=%+v", detailC.Relations)
	}
}

func TestADTrustPerspectives(t *testing.T) {
	d, err := Open(scratchDSN(t, "ad_trust_perspectives"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "Trust Views")

	makeDomain := func(key, fqdn string) int64 {
		t.Helper()
		refID := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_domain", key, fqdn)
		if _, err := d.Exec(`
INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, fqdn, netbios)
VALUES ($1,$2,$3,$4,$5)`, refID, scope.ID, key, fqdn, key); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	alphaRef := makeDomain("alpha.test", "alpha.test")
	betaRef := makeDomain("beta.test", "beta.test")
	if _, err := d.Exec(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, direction,
                            confidence, state, source_kind, source_id, evidence)
VALUES ($1,$2,$3,'trusts','directed',0.95,'observed','ad_directory','source:1',
        '{"direction":"outbound","type":"forest","attributes":"0x8"}'::jsonb)`,
		scope.ID, alphaRef, betaRef); err != nil {
		t.Fatal(err)
	}
	findTrust := func(domainRef int64) map[string]any {
		t.Helper()
		detail, err := store.Detail(AssetPlaneIntranet, scope, domainRef)
		if err != nil {
			t.Fatalf("domain detail %d: %v", domainRef, err)
		}
		if detail.Structured == nil || len(detail.Structured.Trusts) != 1 {
			t.Fatalf("domain %d trusts=%+v", domainRef, detail.Structured)
		}
		return detail.Structured.Trusts[0]
	}

	alphaTrust := findTrust(alphaRef)
	if alphaTrust["fqdn"] != "beta.test" || alphaTrust["relation_role"] != "outgoing" ||
		alphaTrust["stored_direction"] != "outbound" || alphaTrust["relation_direction"] != "outbound" {
		t.Fatalf("alpha outgoing trust=%v", alphaTrust)
	}
	betaTrust := findTrust(betaRef)
	if betaTrust["fqdn"] != "alpha.test" || betaTrust["relation_role"] != "incoming" ||
		betaTrust["stored_direction"] != "outbound" || betaTrust["relation_direction"] != "inbound" {
		t.Fatalf("beta incoming trust=%v", betaTrust)
	}

	for _, evidence := range []string{
		`{"direction":"bidirectional","type":"forest","attributes":"0x8"}`,
		`{"direction":"inbound","type":"forest","attributes":"0x8"}`,
	} {
		if _, err := d.Exec(`
UPDATE asset_relations SET evidence=$3::jsonb
WHERE owner_scope_id=$1 AND from_ref_id=$2 AND relation_kind='trusts'`,
			scope.ID, alphaRef, evidence); err != nil {
			t.Fatal(err)
		}
	}
	alphaInbound := findTrust(alphaRef)
	betaOutbound := findTrust(betaRef)
	if alphaInbound["relation_direction"] != "inbound" || betaOutbound["relation_direction"] != "outbound" {
		t.Fatalf("inbound perspective alpha=%v beta=%v", alphaInbound, betaOutbound)
	}

	list, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scope, Type: "ad_domain", Limit: 10,
	})
	if err != nil {
		t.Fatalf("list AD domains: %v", err)
	}
	foundTrustCount := false
	for _, item := range list.Items {
		if item.RefID == alphaRef {
			if got, _ := item.Attrs["trust_count"].(float64); got != 1 {
				t.Fatalf("alpha item trust_count=%v attrs=%v", item.Attrs["trust_count"], item.Attrs)
			}
			foundTrustCount = true
		}
	}
	if !foundTrustCount {
		t.Fatal("alpha domain not returned in list")
	}
}

func TestEntraFederationRelationsFromDomainAuth(t *testing.T) {
	d, err := Open(scratchDSN(t, "entra_federation_domain_auth"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "Federation")
	base := time.Now().UTC().Add(-time.Hour)

	adSrc := assetplane.SourceRuntime{ID: 71, SourceKind: "ad_directory"}
	if _, err := store.ApplyADSnapshot(scope.ID, adSrc, &assetplane.ADSnapshot{
		Full: true, Complete: true, StartedAt: base,
		Forest: &assetplane.ADForest{RootDomain: "corp.test", Name: "CORP", SID: "S-1-5-21-100"},
		Domains: []assetplane.ADDomain{{
			FQDN: "corp.test", NetBIOS: "CORP", SID: "S-1-5-21-100", ForestRootDomain: "corp.test",
			Extra: map[string]any{"base_dn": "DC=corp,DC=test", "domain_fqdn": "corp.test"},
		}},
		Capabilities: []assetplane.CapabilityResult{{Key: "ad_directory", State: "ready"}},
	}); err != nil {
		t.Fatalf("apply AD snapshot: %v", err)
	}
	var domainRef int64
	if err := d.QueryRow(`
SELECT ref_id FROM ad_domains WHERE owner_scope_id=$1 AND fqdn='corp.test'`, scope.ID).Scan(&domainRef); err != nil {
		t.Fatal(err)
	}
	entraSrc := assetplane.SourceRuntime{ID: 72, SourceKind: "entra_directory"}
	applyEntra := func(at time.Time, configs []assetplane.EntraFederationConfig) {
		t.Helper()
		if _, err := store.ApplyEntraSnapshot(scope.ID, entraSrc, &assetplane.EntraSnapshot{
			TenantID: "tenant-fed", DisplayName: "Contoso", VerifiedDomains: []string{"corp.test"},
			Full: true, Complete: true, StartedAt: at,
			FederationConfigs: configs,
			Capabilities:      []assetplane.CapabilityResult{{Key: "entra_federation", State: "ready"}},
		}); err != nil {
			t.Fatalf("apply Entra snapshot at %s: %v", at, err)
		}
	}
	federationRelation := func() (string, string, map[string]any) {
		t.Helper()
		var kind, state, raw string
		var count int
		if err := d.QueryRow(`
SELECT count(*) FROM asset_relations WHERE owner_scope_id=$1 AND source_kind='entra_federation'`, scope.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 0 {
			return "", "", nil
		}
		if count != 1 {
			t.Fatalf("entra federation relations=%d, want 1", count)
		}
		if err := d.QueryRow(`
SELECT relation_kind, state, evidence::text
FROM asset_relations
WHERE owner_scope_id=$1 AND source_kind='entra_federation'`, scope.ID).Scan(&kind, &state, &raw); err != nil {
			t.Fatal(err)
		}
		evidence := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
			t.Fatal(err)
		}
		return kind, state, evidence
	}

	// Same verified domain alone must not create an AD/Entra relationship.
	applyEntra(base.Add(10*time.Minute), nil)
	if kind, _, _ := federationRelation(); kind != "" {
		t.Fatalf("federation relation created without domain_auth config: %q", kind)
	}

	applyEntra(base.Add(20*time.Minute), []assetplane.EntraFederationConfig{{
		ConfigKind: "domain_auth", Identifier: "corp.test", DisplayName: "corp.test", Enabled: true,
		Details: map[string]any{"authentication_type": "Managed"},
	}})
	kind, state, evidence := federationRelation()
	if kind != "domain_config" || state != "candidate" {
		t.Fatalf("managed federation relation kind=%q state=%q evidence=%v", kind, state, evidence)
	}
	if evidence["config_kind"] != "domain_auth" || evidence["identifier"] != "corp.test" ||
		evidence["authentication_type"] != "Managed" || evidence["federated"] != false {
		t.Fatalf("managed federation evidence=%v", evidence)
	}

	applyEntra(base.Add(30*time.Minute), []assetplane.EntraFederationConfig{{
		ConfigKind: "domain_auth", Identifier: "corp.test", DisplayName: "corp.test", Enabled: true,
		Details: map[string]any{"authentication_type": "Federated"},
	}})
	kind, state, evidence = federationRelation()
	if kind != "federates_with" || state != "observed" {
		t.Fatalf("federated relation kind=%q state=%q evidence=%v", kind, state, evidence)
	}
	if evidence["config_kind"] != "domain_auth" || evidence["identifier"] != "corp.test" ||
		evidence["authentication_type"] != "Federated" || evidence["federated"] != true {
		t.Fatalf("federated evidence=%v", evidence)
	}

	var tenantRef int64
	if err := d.QueryRow(`
SELECT ref_id FROM cloud_tenants WHERE owner_scope_id=$1 AND tenant_id='tenant-fed'`, scope.ID).Scan(&tenantRef); err != nil {
		t.Fatal(err)
	}
	var relationFrom, relationTo int64
	if err := d.QueryRow(`
SELECT from_ref_id, to_ref_id FROM asset_relations
WHERE owner_scope_id=$1 AND source_kind='entra_federation'`, scope.ID).Scan(&relationFrom, &relationTo); err != nil {
		t.Fatal(err)
	}
	if relationFrom != tenantRef || relationTo != domainRef {
		t.Fatalf("federation edge %d->%d, want %d->%d", relationFrom, relationTo, tenantRef, domainRef)
	}

	cloudList, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneCloud, Owner: scope, Type: "aad_tenant", Limit: 10,
	})
	if err != nil {
		t.Fatalf("list AAD tenants: %v", err)
	}
	if len(cloudList.Items) != 1 {
		t.Fatalf("AAD tenants=%d, want 1", len(cloudList.Items))
	}
	linked, _ := cloudList.Items[0].Attrs["linked_ad_domains"].([]any)
	if len(linked) != 1 || linked[0] != "corp.test" {
		t.Fatalf("linked_ad_domains=%v attrs=%v", linked, cloudList.Items[0].Attrs)
	}

	// A complete federation collection with no active config removes the edge.
	applyEntra(base.Add(40*time.Minute), nil)
	if kind, _, _ := federationRelation(); kind != "" {
		t.Fatalf("stale federation relation survived complete refresh: %q", kind)
	}
}
