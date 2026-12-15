package db

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func newADPlaneTestScope(t *testing.T, d *DB, suffix string) (*AssetPlaneStore, AssetOwnerScope, int64) {
	t.Helper()
	store := d.AssetPlanes()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s %d", suffix, time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	return store, scope, companyID
}

func TestApplyADSnapshotMultiDomainIdentityAndTrust(t *testing.T) {
	d, err := Open(scratchDSN(t, "ad_multi_domain"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "AD Multi")
	started := time.Now().UTC().Add(-time.Hour)
	src := assetplane.SourceRuntime{ID: 41, SourceKind: "ad_directory"}
	rootSID := "S-1-5-21-100-200-300"
	childSID := "S-1-5-21-400-500-600"
	trustSID := "S-1-5-21-700-800-900"
	snap := &assetplane.ADSnapshot{
		Full:      true,
		Complete:  true,
		StartedAt: started,
		Forest:    &assetplane.ADForest{RootDomain: "corp.test", Name: "CORP", SID: rootSID},
		Domains: []assetplane.ADDomain{
			{
				FQDN: "eu.corp.test", NetBIOS: "EU", SID: childSID, ForestRootDomain: "corp.test",
				Extra: map[string]any{"base_dn": "DC=eu,DC=corp,DC=test", "domain_fqdn": "eu.corp.test"},
			},
			{
				FQDN: "corp.test", NetBIOS: "CORP", SID: rootSID, ForestRootDomain: "corp.test",
				Extra: map[string]any{"base_dn": "DC=corp,DC=test", "domain_fqdn": "corp.test"},
			},
			{
				FQDN: "partner.test", NetBIOS: "PARTNER", SID: trustSID, IsTrust: true,
				TrustPartner: "partner.test", TrustDirection: "bidirectional", TrustType: "forest",
				TrustAttributes: "0x8", Extra: map[string]any{
					"trusted_by": "corp.test", "domain_fqdn": "corp.test",
				},
			},
		},
		Users: []assetplane.ADUser{
			{
				ObjectGUID: "11111111-1111-1111-1111-111111111111", ObjectSID: "S-1-5-21-400-500-600-1001",
				SAMAccountName: "Administrator", UPN: "administrator@eu.corp.test", DisplayName: "Administrator",
				DomainFQDN: "eu.corp.test", Extra: map[string]any{"distinguished_name": "CN=Administrator,DC=eu,DC=corp,DC=test"},
			},
			{
				ObjectGUID: "22222222-2222-2222-2222-222222222222", ObjectSID: "S-1-5-21-100-200-300-1001",
				SAMAccountName: "Administrator", UPN: "administrator@corp.test", DisplayName: "Administrator",
				DomainFQDN: "corp.test", Extra: map[string]any{"distinguished_name": "CN=Administrator,DC=corp,DC=test"},
			},
		},
		Groups: []assetplane.ADGroup{
			{
				ObjectGUID: "33333333-3333-3333-3333-333333333333", ObjectSID: "S-1-5-21-400-500-600-512",
				SAMAccountName: "Domain Admins", DisplayName: "Domain Admins", DomainFQDN: "eu.corp.test",
				Extra: map[string]any{"distinguished_name": "CN=Domain Admins,DC=eu,DC=corp,DC=test"},
			},
			{
				ObjectGUID: "44444444-4444-4444-4444-444444444444", ObjectSID: "S-1-5-21-100-200-300-512",
				SAMAccountName: "Domain Admins", DisplayName: "Domain Admins", DomainFQDN: "corp.test",
				Extra: map[string]any{"distinguished_name": "CN=Domain Admins,DC=corp,DC=test"},
			},
		},
		Computers: []assetplane.ADComputer{
			{
				ObjectGUID: "55555555-5555-5555-5555-555555555555", ObjectSID: "S-1-5-21-400-500-600-1101",
				SAMAccountName: "DC01", Hostname: "DC01", FQDN: "dc01.eu.corp.test", DomainFQDN: "eu.corp.test",
				IsDomainController: true, AccountEnabled: true,
				Extra: map[string]any{"distinguished_name": "CN=DC01,DC=eu,DC=corp,DC=test"},
			},
			{
				ObjectGUID: "66666666-6666-6666-6666-666666666666", ObjectSID: "S-1-5-21-100-200-300-1101",
				SAMAccountName: "DC01", Hostname: "DC01", FQDN: "dc01.corp.test", DomainFQDN: "corp.test",
				IsDomainController: true, AccountEnabled: true,
				Extra: map[string]any{"distinguished_name": "CN=DC01,DC=corp,DC=test"},
			},
		},
		ACLs: []assetplane.ADACLEntry{
			{DomainFQDN: "eu.corp.test", ObjectDN: "CN=DC01,DC=eu,DC=corp,DC=test", TrusteeSID: "S-1-5-21-400-500-600-512", AccessType: "allow", AccessMask: 1},
			{DomainFQDN: "corp.test", ObjectDN: "CN=DC01,DC=corp,DC=test", TrusteeSID: "S-1-5-21-100-200-300-512", AccessType: "allow", AccessMask: 1},
		},
		ADCSAuthorities: []assetplane.ADCSAuthority{
			{Key: "eu-ca", Name: "EU-CA", DNSHostName: "ca.eu.corp.test", DomainFQDN: "eu.corp.test"},
		},
		ADCSTemplates: []assetplane.ADCSTemplate{
			{Key: "user", Name: "User", DomainFQDN: "corp.test"},
		},
		OUs: []assetplane.ADOU{
			{Key: "ou-eu", Name: "EU", DN: "OU=EU,DC=eu,DC=corp,DC=test", DomainFQDN: "eu.corp.test"},
			{Key: "ou-root", Name: "ROOT", DN: "OU=ROOT,DC=corp,DC=test", DomainFQDN: "corp.test"},
		},
		GPOs: []assetplane.ADGPO{
			{Key: "gpo-eu", DisplayName: "EU Policy", DN: "CN=EU,CN=Policies,CN=System,DC=eu,DC=corp,DC=test", DomainFQDN: "eu.corp.test"},
			{Key: "gpo-root", DisplayName: "Root Policy", DN: "CN=Root,CN=Policies,CN=System,DC=corp,DC=test", DomainFQDN: "corp.test"},
		},
		Capabilities: []assetplane.CapabilityResult{
			{Key: "ad_directory", State: "ready"},
			{Key: "ad_acl", State: "ready"},
			{Key: "ad_adcs", State: "ready"},
			{Key: "ad_ou_gpo", State: "ready"},
		},
	}
	result, err := store.ApplyADSnapshot(scope.ID, src, snap)
	if err != nil {
		t.Fatalf("apply AD snapshot: %v", err)
	}
	if result.Counts["ad_domain"] != 2 {
		t.Fatalf("ad_domain result count = %d, want 2", result.Counts["ad_domain"])
	}

	var forestRef int64
	var forestKey, forestSID string
	if err := d.QueryRow(`SELECT ref_id, forest_key, forest_root_sid FROM ad_forests WHERE owner_scope_id=$1`, scope.ID).
		Scan(&forestRef, &forestKey, &forestSID); err != nil {
		t.Fatal(err)
	}
	if forestKey != "sid:"+rootSID || forestSID != rootSID {
		t.Fatalf("forest key=%q sid=%q", forestKey, forestSID)
	}

	var totalDomains, realDomains int
	if err := d.QueryRow(`
SELECT count(*), count(*) FILTER (WHERE COALESCE(extra->>'is_trust','false') <> 'true')
FROM ad_domains WHERE owner_scope_id=$1`, scope.ID).Scan(&totalDomains, &realDomains); err != nil {
		t.Fatal(err)
	}
	if totalDomains != 3 || realDomains != 2 {
		t.Fatalf("domains total=%d real=%d, want 3/2", totalDomains, realDomains)
	}
	for fqdn, wantSID := range map[string]string{"eu.corp.test": childSID, "corp.test": rootSID} {
		var key, sid string
		var fref int64
		if err := d.QueryRow(`SELECT domain_key, domain_sid, forest_ref_id FROM ad_domains WHERE owner_scope_id=$1 AND fqdn=$2`, scope.ID, fqdn).
			Scan(&key, &sid, &fref); err != nil {
			t.Fatalf("domain %s: %v", fqdn, err)
		}
		if key != "sid:"+wantSID || sid != wantSID || fref != forestRef {
			t.Fatalf("domain %s key=%q sid=%q forest=%d", fqdn, key, sid, fref)
		}
	}
	var trustDomainSID, trustSIDValue string
	var trustForestRefNull bool
	if err := d.QueryRow(`
SELECT domain_sid, COALESCE(extra->>'trust_sid',''), forest_ref_id IS NULL
FROM ad_domains WHERE owner_scope_id=$1 AND fqdn='partner.test'`, scope.ID).
		Scan(&trustDomainSID, &trustSIDValue, &trustForestRefNull); err != nil {
		t.Fatal(err)
	}
	if trustDomainSID != "" || trustSIDValue != trustSID || !trustForestRefNull {
		t.Fatalf("trust row sid=%q trust_sid=%q forestNull=%v", trustDomainSID, trustSIDValue, trustForestRefNull)
	}

	overview, err := store.Overview(AssetPlaneIntranet, scope)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Counts["ad_domain"] != 2 || overview.Counts["host"] != 2 {
		t.Fatalf("overview counts = %#v", overview.Counts)
	}
	list, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Type: "ad_domain"})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 2 {
		t.Fatalf("AD domain list total = %d, want 2", list.Total)
	}
	for _, item := range list.Items {
		if item.Name == "partner.test" {
			t.Fatal("trust partner leaked into the ordinary AD domain list")
		}
	}

	var domainDetailRef int64
	if err := d.QueryRow(`SELECT ref_id FROM ad_domains WHERE owner_scope_id=$1 AND fqdn='corp.test'`, scope.ID).Scan(&domainDetailRef); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(AssetPlaneIntranet, scope, domainDetailRef)
	if err != nil {
		t.Fatalf("domain detail: %v", err)
	}
	if detail.Structured == nil || len(detail.Structured.Trusts) != 1 ||
		detail.Structured.Trusts[0]["fqdn"] != "partner.test" {
		t.Fatalf("domain trusts = %+v", detail.Structured)
	}

	var sameNameUsers, sameNameHosts, trustRelations int
	if err := d.QueryRow(`
SELECT count(*), count(DISTINCT ad_domain_ref_id)
FROM intranet_identities
WHERE owner_scope_id=$1 AND identity_source='ad' AND username='Administrator'`, scope.ID).
		Scan(&sameNameUsers, new(int)); err != nil {
		t.Fatal(err)
	}
	if sameNameUsers != 2 {
		t.Fatalf("same-name users = %d, want 2", sameNameUsers)
	}
	var userDomainCount int
	if err := d.QueryRow(`
SELECT count(DISTINCT ad_domain_ref_id)
FROM intranet_identities
WHERE owner_scope_id=$1 AND identity_source='ad' AND username='Administrator'`, scope.ID).Scan(&userDomainCount); err != nil {
		t.Fatal(err)
	}
	if userDomainCount != 2 {
		t.Fatalf("user domain refs = %d, want 2", userDomainCount)
	}
	if err := d.QueryRow(`
SELECT count(DISTINCT h.ref_id), count(DISTINCT b.ad_domain_ref_id)
FROM intranet_hosts h
JOIN host_directory_bindings b ON b.host_ref_id=h.ref_id AND b.binding_kind='ad_domain'
WHERE h.owner_scope_id=$1 AND h.hostname='DC01'`, scope.ID).Scan(&sameNameHosts, new(int)); err != nil {
		t.Fatal(err)
	}
	if sameNameHosts != 2 {
		t.Fatalf("same-name hosts = %d, want 2", sameNameHosts)
	}
	var hostDomainCount int
	if err := d.QueryRow(`
SELECT count(DISTINCT b.ad_domain_ref_id)
FROM intranet_hosts h
JOIN host_directory_bindings b ON b.host_ref_id=h.ref_id AND b.binding_kind='ad_domain'
WHERE h.owner_scope_id=$1 AND h.hostname='DC01'`, scope.ID).Scan(&hostDomainCount); err != nil {
		t.Fatal(err)
	}
	if hostDomainCount != 2 {
		t.Fatalf("host domain refs = %d, want 2", hostDomainCount)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE owner_scope_id=$1 AND relation_kind='trusts'`, scope.ID).Scan(&trustRelations); err != nil {
		t.Fatal(err)
	}
	if trustRelations != 1 {
		t.Fatalf("trust relations = %d, want 1", trustRelations)
	}
	var containsDomains int
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE owner_scope_id=$1 AND from_ref_id=$2 AND relation_kind='contains'`, scope.ID, forestRef).Scan(&containsDomains); err != nil {
		t.Fatal(err)
	}
	if containsDomains != 2 {
		t.Fatalf("forest contains relations = %d, want 2", containsDomains)
	}
	var authorityFQDN, templateFQDN string
	if err := d.QueryRow(`
SELECT d.fqdn FROM adcs_authorities a JOIN ad_domains d ON d.ref_id=a.domain_ref_id
WHERE a.owner_scope_id=$1 AND a.authority_key='eu-ca'`, scope.ID).Scan(&authorityFQDN); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
SELECT d.fqdn FROM adcs_templates t JOIN ad_domains d ON d.ref_id=t.domain_ref_id
WHERE t.owner_scope_id=$1 AND t.template_key='user'`, scope.ID).Scan(&templateFQDN); err != nil {
		t.Fatal(err)
	}
	if authorityFQDN != "eu.corp.test" || templateFQDN != "corp.test" {
		t.Fatalf("ADCS authority domain=%q template domain=%q", authorityFQDN, templateFQDN)
	}
}

func TestApplyADSnapshotStableIdentityAcrossDomainRename(t *testing.T) {
	d, err := Open(scratchDSN(t, "ad_identity_rename"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "AD Rename")
	base := time.Now().UTC().Add(-time.Hour)

	legacyForest := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_forest", "intranet:ad_forest:old.test", "OLD")
	if _, err := d.Exec(`
INSERT INTO ad_forests(ref_id, owner_scope_id, forest_key, forest_root_sid, root_domain, name)
VALUES ($1,$2,'old.test','S-1-5-21-2100','old.test','OLD')`, legacyForest, scope.ID); err != nil {
		t.Fatal(err)
	}
	legacyDomain := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_domain", "intranet:ad_domain:old.test", "OLD")
	if _, err := d.Exec(`
INSERT INTO ad_domains(ref_id, owner_scope_id, forest_ref_id, domain_key, domain_sid, fqdn, netbios)
VALUES ($1,$2,$3,'old.test','S-1-5-21-2200','old.test','OLD')`, legacyDomain, scope.ID, legacyForest); err != nil {
		t.Fatal(err)
	}

	first := &assetplane.ADSnapshot{
		Full: true, Complete: true, StartedAt: base,
		Forest: &assetplane.ADForest{RootDomain: "old.test", Name: "OLD", SID: "S-1-5-21-2100"},
		Domains: []assetplane.ADDomain{{
			FQDN: "old.test", NetBIOS: "OLD", SID: "S-1-5-21-2200", ForestRootDomain: "old.test",
			Extra: map[string]any{"base_dn": "DC=old,DC=test", "domain_fqdn": "old.test"},
		}},
		Users: []assetplane.ADUser{{
			ObjectGUID: "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb", ObjectSID: "S-1-5-21-2200-1001",
			SAMAccountName: "alice", UPN: "alice@old.test", DisplayName: "Alice", DomainFQDN: "old.test",
			Extra: map[string]any{"distinguished_name": "CN=Alice,DC=old,DC=test"},
		}},
		Computers: []assetplane.ADComputer{{
			ObjectGUID: "cccccccc-1111-2222-3333-dddddddddddd", ObjectSID: "S-1-5-21-2200-2001",
			SAMAccountName: "DC01", Hostname: "DC01", FQDN: "dc01.old.test", DomainFQDN: "old.test",
			IsDomainController: true, AccountEnabled: true,
			Extra: map[string]any{"distinguished_name": "CN=DC01,DC=old,DC=test"},
		}},
		Capabilities: []assetplane.CapabilityResult{{Key: "ad_directory", State: "ready"}},
	}
	src := assetplane.SourceRuntime{ID: 42, SourceKind: "ad_directory"}
	if _, err := store.ApplyADSnapshot(scope.ID, src, first); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	var forestRef, domainRef, userRef, hostRef int64
	var domainKey, userKey, hostKey string
	if err := d.QueryRow(`SELECT ref_id, forest_key FROM ad_forests WHERE owner_scope_id=$1`, scope.ID).Scan(&forestRef, &domainKey); err != nil {
		t.Fatal(err)
	}
	if forestRef != legacyForest || domainKey != "sid:S-1-5-21-2100" {
		t.Fatalf("forest ref/key = %d/%q", forestRef, domainKey)
	}
	if err := d.QueryRow(`SELECT ref_id, domain_key FROM ad_domains WHERE owner_scope_id=$1 AND fqdn='old.test'`, scope.ID).Scan(&domainRef, &userKey); err != nil {
		t.Fatal(err)
	}
	if domainRef != legacyDomain || userKey != "sid:S-1-5-21-2200" {
		t.Fatalf("domain ref/key = %d/%q", domainRef, userKey)
	}
	if err := d.QueryRow(`SELECT ref_id, identity_key FROM intranet_identities WHERE owner_scope_id=$1 AND identity_source='ad'`, scope.ID).Scan(&userRef, &userKey); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT ref_id, host_key FROM intranet_hosts WHERE owner_scope_id=$1 AND host_key LIKE 'ad:%'`, scope.ID).Scan(&hostRef, &hostKey); err != nil {
		t.Fatal(err)
	}

	second := &assetplane.ADSnapshot{
		Full: true, Complete: true, StartedAt: base.Add(time.Minute),
		Forest: &assetplane.ADForest{RootDomain: "renamed.test", Name: "RENAMED", SID: "S-1-5-21-2100"},
		Domains: []assetplane.ADDomain{{
			FQDN: "renamed.test", NetBIOS: "RENAMED", SID: "S-1-5-21-2200", ForestRootDomain: "renamed.test",
			Extra: map[string]any{"base_dn": "DC=renamed,DC=test", "domain_fqdn": "renamed.test"},
		}},
		Users: []assetplane.ADUser{{
			ObjectGUID: "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb", ObjectSID: "S-1-5-21-2200-1001",
			SAMAccountName: "alice-renamed", UPN: "alice.renamed@renamed.test", DisplayName: "Alice Renamed",
			DomainFQDN: "renamed.test", Extra: map[string]any{"distinguished_name": "CN=Alice,DC=renamed,DC=test"},
		}},
		Computers: []assetplane.ADComputer{{
			ObjectGUID: "cccccccc-1111-2222-3333-dddddddddddd", ObjectSID: "S-1-5-21-2200-2001",
			SAMAccountName: "DC02", Hostname: "DC02", FQDN: "dc02.renamed.test", DomainFQDN: "renamed.test",
			IsDomainController: true, AccountEnabled: true,
			Extra: map[string]any{"distinguished_name": "CN=DC02,DC=renamed,DC=test"},
		}},
		Capabilities: []assetplane.CapabilityResult{{Key: "ad_directory", State: "ready"}},
	}
	if _, err := store.ApplyADSnapshot(scope.ID, src, second); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	var gotForestRef, gotDomainRef, gotUserRef, gotHostRef int64
	if err := d.QueryRow(`SELECT ref_id FROM ad_forests WHERE owner_scope_id=$1`, scope.ID).Scan(&gotForestRef); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT ref_id FROM ad_domains WHERE owner_scope_id=$1 AND fqdn='renamed.test'`, scope.ID).Scan(&gotDomainRef); err != nil {
		t.Fatal(err)
	}
	var gotUserKey string
	if err := d.QueryRow(`SELECT ref_id, identity_key FROM intranet_identities WHERE owner_scope_id=$1 AND identity_source='ad'`, scope.ID).Scan(&gotUserRef, &gotUserKey); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND fqdn='dc02.renamed.test'`, scope.ID).Scan(&gotHostRef); err != nil {
		t.Fatal(err)
	}
	if gotForestRef != forestRef || gotDomainRef != domainRef || gotUserRef != userRef || gotHostRef != hostRef {
		t.Fatalf("stable refs changed: forest %d->%d domain %d->%d user %d->%d host %d->%d",
			forestRef, gotForestRef, domainRef, gotDomainRef, userRef, gotUserRef, hostRef, gotHostRef)
	}
	if gotUserKey != userKey {
		t.Fatalf("identity key changed across rename: %q -> %q", userKey, gotUserKey)
	}
	var forestCount, domainCount, userCount, hostCount int
	if err := d.QueryRow(`SELECT count(*) FROM ad_forests WHERE owner_scope_id=$1`, scope.ID).Scan(&forestCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM ad_domains WHERE owner_scope_id=$1`, scope.ID).Scan(&domainCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM intranet_identities WHERE owner_scope_id=$1 AND identity_source='ad'`, scope.ID).Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1`, scope.ID).Scan(&hostCount); err != nil {
		t.Fatal(err)
	}
	if forestCount != 1 || domainCount != 1 || userCount != 1 || hostCount != 1 {
		t.Fatalf("duplicate rows after rename: forest=%d domain=%d user=%d host=%d", forestCount, domainCount, userCount, hostCount)
	}
	var newFQDN, newUPN, newHostFQDN string
	_ = d.QueryRow(`SELECT fqdn FROM ad_domains WHERE ref_id=$1`, domainRef).Scan(&newFQDN)
	_ = d.QueryRow(`SELECT upn FROM intranet_identities WHERE ref_id=$1`, userRef).Scan(&newUPN)
	_ = d.QueryRow(`SELECT fqdn FROM intranet_hosts WHERE ref_id=$1`, hostRef).Scan(&newHostFQDN)
	if newFQDN != "renamed.test" || newUPN != "alice.renamed@renamed.test" || newHostFQDN != "dc02.renamed.test" {
		t.Fatalf("renamed fields not updated: domain=%q upn=%q host=%q", newFQDN, newUPN, newHostFQDN)
	}
}

func TestApplyADSnapshotPartialFailureDoesNotStaleOtherDomains(t *testing.T) {
	d, err := Open(scratchDSN(t, "ad_partial_stale"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "AD Partial")
	src := assetplane.SourceRuntime{ID: 43, SourceKind: "ad_directory"}
	base := time.Now().UTC().Add(-time.Hour)
	build := func(complete bool, names ...string) *assetplane.ADSnapshot {
		snap := &assetplane.ADSnapshot{
			Full: true, Complete: complete, StartedAt: base,
			Forest:       &assetplane.ADForest{RootDomain: "forest.test", Name: "FOREST", SID: "S-1-5-21-3000"},
			Capabilities: []assetplane.CapabilityResult{{Key: "ad_directory", State: "ready"}},
		}
		for i, name := range names {
			sid := fmt.Sprintf("S-1-5-21-31%02d", i)
			fqdn := name + ".forest.test"
			snap.Domains = append(snap.Domains, assetplane.ADDomain{
				FQDN: fqdn, NetBIOS: strings.ToUpper(name), SID: sid, ForestRootDomain: "forest.test",
				Extra: map[string]any{"base_dn": "DC=" + name + ",DC=forest,DC=test", "domain_fqdn": fqdn},
			})
			snap.Computers = append(snap.Computers, assetplane.ADComputer{
				ObjectGUID: fmt.Sprintf("00000000-0000-0000-0000-%012d", i+1), ObjectSID: sid + "-2001",
				SAMAccountName: "DC01", Hostname: "DC01", FQDN: "dc01." + fqdn, DomainFQDN: fqdn,
				AccountEnabled: true, Extra: map[string]any{"distinguished_name": "CN=DC01,DC=" + name + ",DC=forest,DC=test"},
			})
			snap.Users = append(snap.Users, assetplane.ADUser{
				ObjectGUID: fmt.Sprintf("10000000-0000-0000-0000-%012d", i+1), ObjectSID: sid + "-1001",
				SAMAccountName: "alice", UPN: "alice@" + fqdn, DisplayName: "Alice", DomainFQDN: fqdn,
				Extra: map[string]any{"distinguished_name": "CN=Alice,DC=" + name + ",DC=forest,DC=test"},
			})
		}
		return snap
	}
	first := build(true, "a", "b")
	first.StartedAt = base
	if _, err := store.ApplyADSnapshot(scope.ID, src, first); err != nil {
		t.Fatalf("initial apply: %v", err)
	}
	var hostBRef int64
	var userBRef int64
	if err := d.QueryRow(`
SELECT h.ref_id FROM intranet_hosts h
JOIN host_directory_bindings b ON b.host_ref_id=h.ref_id
JOIN ad_domains dom ON dom.ref_id=b.ad_domain_ref_id
WHERE h.owner_scope_id=$1 AND dom.fqdn='b.forest.test'`, scope.ID).Scan(&hostBRef); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
SELECT i.ref_id FROM intranet_identities i
JOIN ad_domains dom ON dom.ref_id=i.ad_domain_ref_id
WHERE i.owner_scope_id=$1 AND dom.fqdn='b.forest.test'`, scope.ID).Scan(&userBRef); err != nil {
		t.Fatal(err)
	}

	partial := build(false, "a")
	partial.StartedAt = base.Add(time.Minute)
	if _, err := store.ApplyADSnapshot(scope.ID, src, partial); err != nil {
		t.Fatalf("partial apply: %v", err)
	}
	assertStatus := func(table string, refID int64, want string) {
		t.Helper()
		var status string
		if err := d.QueryRow(`SELECT status FROM `+table+` WHERE ref_id=$1`, refID).Scan(&status); err != nil {
			t.Fatalf("%s status: %v", table, err)
		}
		if status != want {
			t.Fatalf("%s ref %d status=%q, want %q", table, refID, status, want)
		}
	}
	assertStatus("intranet_hosts", hostBRef, "active")
	assertStatus("intranet_identities", userBRef, "active")

	fullAgain := build(true, "a")
	fullAgain.StartedAt = base.Add(2 * time.Minute)
	result, err := store.ApplyADSnapshot(scope.ID, src, fullAgain)
	if err != nil {
		t.Fatalf("complete apply: %v", err)
	}
	if result.Stale == 0 {
		t.Fatal("complete snapshot with missing domain should stale unseen objects")
	}
	assertStatus("intranet_hosts", hostBRef, "stale")
	assertStatus("intranet_identities", userBRef, "stale")
}

func TestApplyLocalIdentityAndNATViewSnapshots(t *testing.T) {
	d, err := Open(scratchDSN(t, "local_identity_nat"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "Local NAT")
	makeHost := func(key, name string) int64 {
		t.Helper()
		refID := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, name)
		if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,$4,'workgroup')`, refID, scope.ID, key, name); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	hostA := makeHost("local-host-a", "HOSTA")
	hostB := makeHost("local-host-b", "HOSTB")
	src := assetplane.SourceRuntime{ID: 50, SourceKind: "local_identity"}
	started := time.Now().UTC().Add(-time.Hour)
	identitySnap := func(host int, extra map[string]any) *assetplane.LocalIdentitySnapshot {
		return &assetplane.LocalIdentitySnapshot{
			Full: true, StartedAt: started,
			Identities: []assetplane.LocalIdentity{{
				Username: "Administrator", DisplayName: "Administrator", Subtype: "local_user",
				IsAdmin: true, Extra: extra,
			}},
		}
	}
	secretExtra := map[string]any{
		"password": "plain-secret", "nt_hash": "hash-secret", "ticket": "ticket-secret",
		"access_token": "token-secret", "private_key": "key-secret", "safe": "visible",
	}
	if _, err := store.ApplyLocalIdentitySnapshot(scope.ID, hostA, src, identitySnap(1, secretExtra)); err != nil {
		t.Fatalf("apply host A local identities: %v", err)
	}
	if _, err := store.ApplyLocalIdentitySnapshot(scope.ID, hostB, src, identitySnap(2, nil)); err != nil {
		t.Fatalf("apply host B local identities: %v", err)
	}
	var localCount, localHosts int
	if err := d.QueryRow(`
SELECT count(*), count(DISTINCT host_ref_id)
FROM intranet_identities
WHERE owner_scope_id=$1 AND identity_source='local' AND username='Administrator'`, scope.ID).
		Scan(&localCount, &localHosts); err != nil {
		t.Fatal(err)
	}
	if localCount != 2 || localHosts != 2 {
		t.Fatalf("local identities count=%d hosts=%d, want 2/2", localCount, localHosts)
	}
	var extraText string
	if err := d.QueryRow(`SELECT extra::text FROM intranet_identities WHERE owner_scope_id=$1 AND host_ref_id=$2`, scope.ID, hostA).Scan(&extraText); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"plain-secret", "hash-secret", "ticket-secret", "token-secret", "key-secret"} {
		if strings.Contains(extraText, secret) {
			t.Fatalf("local identity extra leaked %q: %s", secret, extraText)
		}
	}
	if !strings.Contains(extraText, "visible") {
		t.Fatalf("safe local identity field was lost: %s", extraText)
	}
	emptySnap := &assetplane.LocalIdentitySnapshot{Full: true, StartedAt: started.Add(time.Minute)}
	if _, err := store.ApplyLocalIdentitySnapshot(scope.ID, hostA, src, emptySnap); err != nil {
		t.Fatalf("stale host A local identities: %v", err)
	}
	var hostAStatus, hostBStatus string
	if err := d.QueryRow(`SELECT status FROM intranet_identities WHERE owner_scope_id=$1 AND host_ref_id=$2`, scope.ID, hostA).Scan(&hostAStatus); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT status FROM intranet_identities WHERE owner_scope_id=$1 AND host_ref_id=$2`, scope.ID, hostB).Scan(&hostBStatus); err != nil {
		t.Fatal(err)
	}
	if hostAStatus != "stale" || hostBStatus != "active" {
		t.Fatalf("local identity stale statuses hostA=%q hostB=%q", hostAStatus, hostBStatus)
	}

	natSrc := assetplane.SourceRuntime{ID: 51, SourceKind: "nat_view"}
	natSnap := &assetplane.NATViewSnapshot{
		Full: true, StartedAt: started,
		Views: []assetplane.NATView{
			{
				OutsideAddress: "198.51.100.10", OutsidePort: 443,
				InsideAddress: "10.0.0.10", InsidePort: 8443, Transport: "tcp", Protocol: "https",
				Extra: map[string]any{"token": "nat-secret", "safe": "ok"},
			},
			{
				OutsideAddress: "[2001:db8::10]", OutsidePort: 22,
				InsideAddress: "fd00::10", InsidePort: 22, Transport: "tcp", Protocol: "ssh",
			},
		},
	}
	if _, err := store.ApplyNATViewSnapshot(scope.ID, hostA, natSrc, natSnap); err != nil {
		t.Fatalf("apply NAT views: %v", err)
	}
	var natCount int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_nat_views WHERE owner_scope_id=$1 AND host_ref_id=$2 AND status='active'`, scope.ID, hostA).Scan(&natCount); err != nil {
		t.Fatal(err)
	}
	if natCount != 2 {
		t.Fatalf("NAT active views = %d, want 2", natCount)
	}
	var natExtra, insideIPv6 string
	if err := d.QueryRow(`
SELECT extra::text, COALESCE((SELECT inside_address::text FROM intranet_nat_views WHERE owner_scope_id=$1 AND host_ref_id=$2 AND protocol='ssh'),'')
FROM intranet_nat_views WHERE owner_scope_id=$1 AND host_ref_id=$2 AND protocol='https'`, scope.ID, hostA).
		Scan(&natExtra, &insideIPv6); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(natExtra, "nat-secret") || !strings.Contains(natExtra, "ok") {
		t.Fatalf("NAT extra redaction failed: %s", natExtra)
	}
	if insideIPv6 == "" || !strings.Contains(insideIPv6, "fd00::10") {
		t.Fatalf("IPv6 NAT inside address = %q", insideIPv6)
	}
	invalidNat := &assetplane.NATViewSnapshot{
		Full: true, StartedAt: started.Add(time.Minute),
		Views: []assetplane.NATView{{OutsideAddress: "198.51.100.11", InsideAddress: "not-an-ip"}},
	}
	if _, err := store.ApplyNATViewSnapshot(scope.ID, hostA, natSrc, invalidNat); err == nil {
		t.Fatal("invalid NAT inside_address must be rejected")
	}
	oneView := &assetplane.NATViewSnapshot{
		Full: true, StartedAt: started.Add(2 * time.Minute),
		Views: []assetplane.NATView{natSnap.Views[0]},
	}
	if _, err := store.ApplyNATViewSnapshot(scope.ID, hostA, natSrc, oneView); err != nil {
		t.Fatalf("stale NAT views: %v", err)
	}
	var activeNAT, staleNAT int
	if err := d.QueryRow(`
SELECT count(*) FILTER (WHERE status='active'), count(*) FILTER (WHERE status='stale')
FROM intranet_nat_views WHERE owner_scope_id=$1 AND host_ref_id=$2`, scope.ID, hostA).
		Scan(&activeNAT, &staleNAT); err != nil {
		t.Fatal(err)
	}
	if activeNAT != 1 || staleNAT != 1 {
		t.Fatalf("NAT active=%d stale=%d, want 1/1", activeNAT, staleNAT)
	}
}

func TestIntranetScanSkipsTrustDomain(t *testing.T) {
	d, err := Open(scratchDSN(t, "scan_trust_domain"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "Scan Trust")
	_ = store
	trustRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_domain", "intranet:ad_domain:fqdn:partner.test", "PARTNER")
	if _, err := d.Exec(`
INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, fqdn, extra)
VALUES ($1,$2,'fqdn:partner.test','partner.test','{"is_trust":true}'::jsonb)`, trustRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "host.partner.test", "host.partner.test")
	if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, fqdn, join_state)
VALUES ($1,$2,'host.partner.test','host','host.partner.test','unknown')`, hostRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	run := func() error {
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		p := &planeIngestTx{
			tx: tx, scopeID: scope.ID, plane: AssetPlaneIntranet, sourceKind: "internal_scan",
			sourceID: "source:1", seenAt: time.Now().UTC(), result: newEmptyApplyResult(),
			evidenceSet: map[int64]bool{},
		}
		if err := p.relateScannedHostToDomain(hostRef, "host.partner.test", false, nil); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	var bindings int
	if err := d.QueryRow(`SELECT count(*) FROM host_directory_bindings WHERE host_ref_id=$1`, hostRef).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 0 {
		t.Fatalf("scan bound host to trust-only domain: %d", bindings)
	}
	realRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_domain", "intranet:ad_domain:sid:S-1-5-21-9999", "PARTNER")
	if _, err := d.Exec(`
INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, domain_sid, fqdn, extra)
VALUES ($1,$2,'sid:S-1-5-21-9999','S-1-5-21-9999','partner.test','{"is_trust":false}'::jsonb)`, realRef, scope.ID); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	var boundRef int64
	if err := d.QueryRow(`SELECT ad_domain_ref_id FROM host_directory_bindings WHERE host_ref_id=$1`, hostRef).Scan(&boundRef); err != nil {
		t.Fatal(err)
	}
	if boundRef != realRef {
		t.Fatalf("scan bound domain ref = %d, want real domain %d", boundRef, realRef)
	}
}
