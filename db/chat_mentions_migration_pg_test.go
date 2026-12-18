package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func mentionRefFor(t *testing.T, d *DB, table, column string, id int64) int64 {
	t.Helper()
	var ref int64
	query := fmt.Sprintf(`SELECT resource_ref_id FROM %s WHERE %s=$1`, table, column)
	if err := d.QueryRow(query, id).Scan(&ref); err != nil {
		t.Fatalf("lookup %s.%s=%d: %v", table, column, id, err)
	}
	return ref
}

func mentionState(t *testing.T, d *DB, ref int64) (lifecycle, label string, canonical sql.NullInt64) {
	t.Helper()
	if err := d.QueryRow(`SELECT lifecycle, safe_label, canonical_ref_id FROM resource_ref_state WHERE resource_ref_id=$1`, ref).
		Scan(&lifecycle, &label, &canonical); err != nil {
		t.Fatalf("state for ref %d: %v", ref, err)
	}
	return lifecycle, label, canonical
}

func mentionSearchLabel(t *testing.T, d *DB, ref int64) (string, bool) {
	t.Helper()
	var label string
	err := d.QueryRow(`SELECT label FROM resource_search_documents WHERE resource_ref_id=$1`, ref).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("search document for ref %d: %v", ref, err)
	}
	return label, true
}

func TestChatMentionLifecycleMigration(t *testing.T) {
	d, err := Open(scratchDSN(t, "chat_mentions_lifecycle"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	stamp := time.Now().UnixNano()

	// Companies keep one permanent identity across rename, and deletion leaves a tombstone.
	var companyID int64
	companyName := fmt.Sprintf("Mention Lifecycle %d", stamp)
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		companyName, fmt.Sprintf("mention-lifecycle-%d", stamp)).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	companyRef := mentionRefFor(t, d, "resource_ref_companies", "company_id", companyID)
	life, _, canonical := mentionState(t, d, companyRef)
	if life != "active" || canonical.Valid {
		t.Fatalf("new company state = %s canonical=%v", life, canonical)
	}
	renamed := companyName + " renamed"
	if _, err := d.Exec(`UPDATE companies SET name=$2 WHERE id=$1`, companyID, renamed); err != nil {
		t.Fatal(err)
	}
	if got := mentionRefFor(t, d, "resource_ref_companies", "company_id", companyID); got != companyRef {
		t.Fatalf("company rename changed ref %d -> %d", companyRef, got)
	}
	life, label, _ := mentionState(t, d, companyRef)
	if life != "active" || label != renamed {
		t.Fatalf("renamed company state = %s label=%q", life, label)
	}
	if search, ok := mentionSearchLabel(t, d, companyRef); !ok || search != renamed {
		t.Fatalf("renamed company search label = %q, ok=%v", search, ok)
	}

	// Finding create, merge alias flattening, unmerge, and tombstone.
	var canonicalFinding, duplicateFinding, chainedFinding int64
	if err := d.QueryRow(`INSERT INTO findings(vulnclass,name,severity,summary,status) VALUES('xss','Canonical XSS','high','canonical summary','confirmed') RETURNING id`).Scan(&canonicalFinding); err != nil {
		t.Fatal(err)
	}
	canonicalRef := mentionRefFor(t, d, "resource_ref_findings", "finding_id", canonicalFinding)
	if err := d.QueryRow(`INSERT INTO findings(vulnclass,name,severity,summary,status,duplicate_of)
VALUES('xss','Duplicate XSS','high','duplicate summary','duplicate',$1) RETURNING id`, canonicalFinding).Scan(&duplicateFinding); err != nil {
		t.Fatal(err)
	}
	duplicateRef := mentionRefFor(t, d, "resource_ref_findings", "finding_id", duplicateFinding)
	life, _, canonical = mentionState(t, d, duplicateRef)
	if life != "merged" || !canonical.Valid || canonical.Int64 != canonicalRef {
		t.Fatalf("duplicate finding state = %s canonical=%v want merged -> %d", life, canonical, canonicalRef)
	}
	if _, ok := mentionSearchLabel(t, d, duplicateRef); ok {
		t.Fatal("merged finding still has a search document")
	}

	var eventType string
	if err := d.QueryRow(`SELECT event_type FROM resource_ref_events WHERE resource_ref_id=$1 ORDER BY id DESC LIMIT 1`, duplicateRef).Scan(&eventType); err != nil || eventType != "merged" {
		t.Fatalf("duplicate merge event = %q, err=%v", eventType, err)
	}

	if _, err := d.Exec(`UPDATE findings SET duplicate_of=NULL WHERE id=$1`, duplicateFinding); err != nil {
		t.Fatal(err)
	}
	life, _, canonical = mentionState(t, d, duplicateRef)
	if life != "active" || canonical.Valid {
		t.Fatalf("unmerged finding state = %s canonical=%v", life, canonical)
	}
	if _, ok := mentionSearchLabel(t, d, duplicateRef); !ok {
		t.Fatal("unmerged finding has no search document")
	}
	if err := d.QueryRow(`SELECT event_type FROM resource_ref_events WHERE resource_ref_id=$1 ORDER BY id DESC LIMIT 1`, duplicateRef).Scan(&eventType); err != nil || eventType != "unmerged" {
		t.Fatalf("unmerge event = %q, err=%v", eventType, err)
	}

	// A second-level duplicate is flattened directly to the canonical identity.
	if _, err := d.Exec(`UPDATE findings SET duplicate_of=$2 WHERE id=$1`, duplicateFinding, canonicalFinding); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO findings(vulnclass,name,severity,summary,status,duplicate_of)
VALUES('xss','Chained XSS','high','chained summary','duplicate',$1) RETURNING id`, duplicateFinding).Scan(&chainedFinding); err != nil {
		t.Fatal(err)
	}
	chainedRef := mentionRefFor(t, d, "resource_ref_findings", "finding_id", chainedFinding)
	life, _, canonical = mentionState(t, d, chainedRef)
	if life != "merged" || !canonical.Valid || canonical.Int64 != canonicalRef {
		t.Fatalf("chained duplicate state = %s canonical=%v want merged -> %d", life, canonical, canonicalRef)
	}
	if _, err := d.Exec(`DELETE FROM findings WHERE id=$1`, chainedFinding); err != nil {
		t.Fatal(err)
	}
	// Deleting the duplicate row after it was merged must preserve the alias;
	// the canonical identity survives and the historical ref still resolves.
	life, _, canonical = mentionState(t, d, chainedRef)
	if life != "merged" || !canonical.Valid || canonical.Int64 != canonicalRef {
		t.Fatalf("deleted merged duplicate state = %s canonical=%v", life, canonical)
	}
	if _, ok := mentionSearchLabel(t, d, chainedRef); ok {
		t.Fatal("merged finding still has a search document")
	}
	// A separate active finding deletion writes a real tombstone.
	var deletedFinding int64
	if err := d.QueryRow(`INSERT INTO findings(vulnclass,name,severity,summary,status)
VALUES('ssrf','Deleted SSRF','medium','deleted summary','confirmed') RETURNING id`).Scan(&deletedFinding); err != nil {
		t.Fatal(err)
	}
	deletedRef := mentionRefFor(t, d, "resource_ref_findings", "finding_id", deletedFinding)
	if _, err := d.Exec(`DELETE FROM findings WHERE id=$1`, deletedFinding); err != nil {
		t.Fatal(err)
	}
	life, _, _ = mentionState(t, d, deletedRef)
	if life != "deleted" {
		t.Fatalf("deleted finding lifecycle = %s", life)
	}
	if _, ok := mentionSearchLabel(t, d, deletedRef); ok {
		t.Fatal("deleted finding still has a search document")
	}

	// External assets keep the same asset_ref and resource_ref across type
	// corrections, company deletion (moved to unassigned), and re-attribution.
	var assetID int64
	domain := fmt.Sprintf("mention-%d.example", stamp)
	if err := d.QueryRow(`INSERT INTO assets(type,domain,company_id) VALUES('root_domain',$1,$2) RETURNING id`, domain, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	var assetRefID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&assetRefID); err != nil {
		t.Fatalf("external asset_ref: %v", err)
	}
	assetResourceRef := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", assetRefID)
	if _, err := d.Exec(`UPDATE assets SET type='subdomain' WHERE id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	var updatedAssetRefID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&updatedAssetRefID); err != nil {
		t.Fatal(err)
	}
	if updatedAssetRefID != assetRefID {
		t.Fatalf("external type correction replaced asset_ref %d -> %d", assetRefID, updatedAssetRefID)
	}
	if got := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", updatedAssetRefID); got != assetResourceRef {
		t.Fatalf("external type correction replaced resource_ref %d -> %d", assetResourceRef, got)
	}
	life, _, _ = mentionState(t, d, assetResourceRef)
	if life != "active" {
		t.Fatalf("external asset after type correction lifecycle = %s", life)
	}

	// Create a live intranet host in the same company scope.
	var companyScopeID int64
	if err := d.QueryRow(`SELECT id FROM asset_owner_scopes WHERE kind='company' AND company_id=$1`, companyID).Scan(&companyScopeID); err != nil {
		t.Fatal(err)
	}
	var hostRefID int64
	hostKey := fmt.Sprintf("host-%d", stamp)
	if err := d.QueryRow(`INSERT INTO asset_refs(owner_scope_id,plane,kind,ref_key,display_name)
VALUES($1,'intranet','host',$2,$3) RETURNING id`,
		companyScopeID, hostKey, "HOST-"+hostKey).Scan(&hostRefID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id,owner_scope_id,host_key,hostname,fqdn,ip_addresses)
VALUES($1,$2,$3,$4,$5,$6::text[])`,
		hostRefID, companyScopeID, hostKey, "HOST-"+hostKey, hostKey+".example", marshalStringArray([]string{"10.20.0.9"})); err != nil {
		t.Fatal(err)
	}
	hostResourceRef := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", hostRefID)
	if _, err := d.Exec(`UPDATE intranet_hosts SET status='deleted' WHERE ref_id=$1`, hostRefID); err != nil {
		t.Fatal(err)
	}
	life, _, _ = mentionState(t, d, hostResourceRef)
	if life != "deleted" {
		t.Fatalf("soft-deleted host lifecycle = %s", life)
	}
	if _, err := d.Exec(`UPDATE intranet_hosts SET status='active' WHERE ref_id=$1`, hostRefID); err != nil {
		t.Fatal(err)
	}
	life, _, _ = mentionState(t, d, hostResourceRef)
	if life != "active" {
		t.Fatalf("restored host lifecycle = %s", life)
	}

	// Deleting the company moves the live external asset to the unassigned
	// bucket without changing identity, while the intranet host is tombstoned.
	if _, err := d.Companies().DeleteCompanyWithAssets(companyID, false); err != nil {
		t.Fatal(err)
	}
	life, _, _ = mentionState(t, d, assetResourceRef)
	if life != "active" {
		t.Fatalf("external asset after company delete lifecycle = %s", life)
	}
	var unassigned, assetCompany sql.NullInt64
	if err := d.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE id=$1`, updatedAssetRefID).Scan(&unassigned); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT company_id FROM assets WHERE id=$1`, assetID).Scan(&assetCompany); err != nil {
		t.Fatal(err)
	}
	var fallbackKind string
	if err := d.QueryRow(`SELECT kind FROM asset_owner_scopes WHERE id=$1`, unassigned.Int64).Scan(&fallbackKind); err != nil {
		t.Fatal(err)
	}
	if fallbackKind != "unassigned" || assetCompany.Valid {
		t.Fatalf("external asset after company delete scope=%q company=%v", fallbackKind, assetCompany)
	}
	life, _, _ = mentionState(t, d, hostResourceRef)
	if life != "deleted" {
		t.Fatalf("host after company delete lifecycle = %s", life)
	}

	// Re-attribution keeps both external identities.
	var otherCompanyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		"Other "+companyName, fmt.Sprintf("other-mention-%d", stamp)).Scan(&otherCompanyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE assets SET company_id=$2 WHERE id=$1`, assetID, otherCompanyID); err != nil {
		t.Fatal(err)
	}
	if got := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", updatedAssetRefID); got != assetResourceRef {
		t.Fatalf("reattribution replaced resource_ref %d -> %d", assetResourceRef, got)
	}
	life, _, _ = mentionState(t, d, assetResourceRef)
	if life != "active" {
		t.Fatalf("reattributed asset lifecycle = %s", life)
	}

	// Owner reassignment of an intranet host keeps the same ref and updates its
	// authoritative search scope.
	otherScopeID, err := d.AssetPlanes().ResolveOwnerScope("", otherCompanyID, false)
	if err != nil {
		t.Fatal(err)
	}
	// companyID is gone, so create a fresh host under the other company and move
	// it to the unassigned scope via the public domain service.
	var movableRef int64
	movableKey := fmt.Sprintf("movable-%d", stamp)
	if err := d.QueryRow(`INSERT INTO asset_refs(owner_scope_id,plane,kind,ref_key,display_name)
VALUES($1,'intranet','host',$2,$3) RETURNING id`,
		otherScopeID.ID, movableKey, "MOVE-"+movableKey).Scan(&movableRef); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id,owner_scope_id,host_key,hostname) VALUES($1,$2,$3,$4)`,
		movableRef, otherScopeID.ID, movableKey, "MOVE-"+movableKey); err != nil {
		t.Fatal(err)
	}
	movableResourceRef := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", movableRef)
	// Intranet assets cannot legally be unassigned; move between two companies.
	var moveTargetCompany int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		"Move Target "+companyName, fmt.Sprintf("move-target-%d", stamp)).Scan(&moveTargetCompany); err != nil {
		t.Fatal(err)
	}
	targetScope, err := d.AssetPlanes().ResolveOwnerScope("", moveTargetCompany, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AssetPlanes().ReassignOwner(AssetPlaneIntranet, otherScopeID, movableRef, targetScope, "test"); err != nil {
		t.Fatalf("reassign intranet host: %v", err)
	}
	if got := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", movableRef); got != movableResourceRef {
		t.Fatalf("owner reassignment replaced resource_ref %d -> %d", movableResourceRef, got)
	}
	var scopeKey string
	if err := d.QueryRow(`SELECT scope_keys[1] FROM resource_search_documents WHERE resource_ref_id=$1`, movableResourceRef).Scan(&scopeKey); err != nil {
		t.Fatalf("reassigned host search scope: %v", err)
	}
	if scopeKey != fmt.Sprintf("company:%d", moveTargetCompany) {
		t.Fatalf("reassigned host scope key = %q", scopeKey)
	}

	// Deleting the remaining company and its assets tombstones the external asset.
	if _, err := d.Companies().DeleteCompanyWithAssets(otherCompanyID, true); err != nil {
		t.Fatal(err)
	}
	life, _, _ = mentionState(t, d, assetResourceRef)
	if life != "deleted" {
		t.Fatalf("hard-deleted external asset lifecycle = %s", life)
	}
	var assetFK sql.NullInt64
	if err := d.QueryRow(`SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id=$1`, assetResourceRef).Scan(&assetFK); err != nil {
		t.Fatal(err)
	}
	if assetFK.Valid {
		t.Fatal("hard-deleted external asset mapping still points at asset_ref")
	}
}

func TestChatMentionLegacyAssetMergeAndLegacyMessages(t *testing.T) {
	d, err := Open(scratchDSN(t, "chat_mentions_legacy"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	stamp := time.Now().UnixNano()

	// Exercise the legacy duplicate-merge path: without the canonical unique
	// index two rows can share the key, and the wrapper must record an alias
	// rather than a deleted tombstone for the removed duplicate.
	if _, err := d.Exec(`DROP INDEX uq_av2_canonical_key`); err != nil {
		t.Skipf("canonical unique index not present: %v", err)
	}
	if _, err := d.Exec(`DROP INDEX uq_av2_service_http`); err != nil {
		t.Fatalf("drop legacy service unique index: %v", err)
	}
	url := fmt.Sprintf("https://merge-%d.example/path", stamp)
	var keeperID, duplicateID int64
	if err := d.QueryRow(`INSERT INTO assets(type,url,service_type,service_name) VALUES('service',$1,'http','http') RETURNING id`, url).Scan(&keeperID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO assets(type,url,service_type,service_name) VALUES('service',$1,'http','http') RETURNING id`, url).Scan(&duplicateID); err != nil {
		t.Fatal(err)
	}
	keeperRef := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id",
		int64FromQuery(t, d, `SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, keeperID))
	duplicateRef := mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id",
		int64FromQuery(t, d, `SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, duplicateID))
	var merged int
	if err := d.QueryRow(`SELECT suncrow_merge_duplicate_assets()`).Scan(&merged); err != nil {
		t.Fatalf("merge duplicate assets: %v", err)
	}
	if merged != 1 {
		t.Fatalf("merged count = %d want 1", merged)
	}
	life, _, canonical := mentionState(t, d, duplicateRef)
	if life != "merged" || !canonical.Valid || canonical.Int64 != keeperRef {
		t.Fatalf("legacy asset merge state = %s canonical=%v want merged -> %d", life, canonical, keeperRef)
	}
	if _, err := d.Exec(`CREATE UNIQUE INDEX uq_av2_canonical_key ON assets(canonical_key) WHERE COALESCE(canonical_key,'') <> ''`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE UNIQUE INDEX uq_av2_service_http ON assets(url) WHERE type='service' AND service_type='http'`); err != nil {
		t.Fatal(err)
	}

	// Legacy messages only get display parts; they never consult current
	// resources or manufacture a binding.
	var convID int64
	if err := d.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES('auto','legacy') RETURNING id`).Scan(&convID); err != nil {
		t.Fatal(err)
	}
	legacy := "old @[finding#1 first title] and @[asset#9223372036854775807 removed]"
	var activityID int64
	if err := d.QueryRow(`INSERT INTO conversation_activities(conversation_id,kind,detail) VALUES($1,'user',$2) RETURNING id`, convID, legacy).Scan(&activityID); err != nil {
		t.Fatal(err)
	}
	// The migration backfill ran before this row existed; invoke the same SQL
	// expression used by the migration to verify its output contract.
	var parts []byte
	if err := d.QueryRow(`UPDATE conversation_activities SET content_version=1, parts=legacy_message_parts(detail) WHERE id=$1 RETURNING parts`, activityID).Scan(&parts); err != nil {
		t.Fatal(err)
	}
	var decoded []MessagePart
	if err := json.Unmarshal(parts, &decoded); err != nil {
		t.Fatalf("decode legacy parts %s: %v", parts, err)
	}
	want := []MessagePart{
		{Type: "text", Text: "old "},
		{Type: "mention", MentionID: "legacy_1", LegacyUntracked: true, Label: "finding #1 · first title"},
		{Type: "text", Text: " and "},
		{Type: "mention", MentionID: "legacy_2", LegacyUntracked: true, Label: "asset #9223372036854775807 · removed"},
	}
	if len(decoded) != len(want) {
		t.Fatalf("legacy parts = %s, want %d parts", parts, len(want))
	}
	for i := range want {
		if decoded[i] != want[i] {
			t.Fatalf("legacy part[%d] = %+v, want %+v", i, decoded[i], want[i])
		}
	}
	var bindings int
	if err := d.QueryRow(`SELECT count(*) FROM message_bindings b JOIN message_envelopes e ON e.message_uid=b.message_uid WHERE e.actor_id=0 AND e.scope_id=$1`, fmt.Sprint(convID)).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 0 {
		t.Fatalf("legacy message unexpectedly created %d bindings", bindings)
	}
}

func TestChatMentionSearchProjectionBranches(t *testing.T) {
	d, err := Open(scratchDSN(t, "chat_mentions_search"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	stamp := time.Now().UnixNano()
	companyID := int64FromQuery(t, d, `INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		fmt.Sprintf("Search Projection %d", stamp), fmt.Sprintf("search-projection-%d", stamp))
	var scopeID int64
	if err := d.QueryRow(`SELECT id FROM asset_owner_scopes WHERE kind='company' AND company_id=$1`, companyID).Scan(&scopeID); err != nil {
		t.Fatal(err)
	}
	insertRef := func(plane, kind, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`INSERT INTO asset_refs(owner_scope_id,plane,kind,ref_key,display_name)
VALUES($1,$2,$3,$4,$5) RETURNING id`, scopeID, plane, kind, key, key).Scan(&id); err != nil {
			t.Fatalf("insert asset_ref %s/%s: %v", plane, kind, err)
		}
		return id
	}
	assertSearch := func(ref int64, wantLabelPart string) {
		t.Helper()
		label, ok := mentionSearchLabel(t, d, mentionRefFor(t, d, "resource_ref_assets", "asset_ref_id", ref))
		if !ok || !strings.Contains(label, wantLabelPart) {
			t.Fatalf("search label for ref %d = %q (found=%v), want %q", ref, label, ok, wantLabelPart)
		}
	}

	// Intranet branches.
	hostRef := insertRef(AssetPlaneIntranet, "host", fmt.Sprintf("host-%d", stamp))
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id,owner_scope_id,host_key,hostname,fqdn,ip_addresses,operating_system,join_state,critical_roles,status)
VALUES($1,$2,$3,$4,$5,$6::text[],'Windows Server 2022','ad_domain',$7::text[],'active')`,
		hostRef, scopeID, fmt.Sprintf("host-%d", stamp), "dc01", fmt.Sprintf("dc01-%d.example", stamp),
		marshalStringArray([]string{"10.20.3.15"}), marshalStringArray([]string{"domain_controller"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(hostRef, "dc01")

	forestRef := insertRef(AssetPlaneIntranet, "ad_forest", fmt.Sprintf("forest-%d", stamp))
	if _, err := d.Exec(`INSERT INTO ad_forests(ref_id,owner_scope_id,forest_key,forest_root_sid,root_domain,name)
VALUES($1,$2,$3,'S-1-5-21-1-2-3',$4,'Northstar Forest')`,
		forestRef, scopeID, fmt.Sprintf("forest-%d", stamp), fmt.Sprintf("forest-%d.example", stamp)); err != nil {
		t.Fatal(err)
	}
	assertSearch(forestRef, "Northstar Forest")

	domainRef := insertRef(AssetPlaneIntranet, "ad_domain", fmt.Sprintf("domain-%d", stamp))
	if _, err := d.Exec(`INSERT INTO ad_domains(ref_id,owner_scope_id,forest_ref_id,domain_key,domain_sid,fqdn,netbios)
VALUES($1,$2,$3,$4,'S-1-5-21-1-2-3-1000',$5,'NORTHSTAR')`,
		domainRef, scopeID, forestRef, fmt.Sprintf("domain-%d", stamp), fmt.Sprintf("domain-%d.example", stamp)); err != nil {
		t.Fatal(err)
	}
	assertSearch(domainRef, fmt.Sprintf("domain-%d.example", stamp))

	identityRef := insertRef(AssetPlaneIntranet, "identity", fmt.Sprintf("identity-%d", stamp))
	if _, err := d.Exec(`INSERT INTO intranet_identities(ref_id,owner_scope_id,identity_key,identity_source,ad_domain_ref_id,
object_guid,sid,username,upn,display_name,subtype,roles,status)
VALUES($1,$2,$3,'ad',$4,'11111111-1111-1111-1111-111111111111','S-1-5-21-1-2-3-1001','alice',$5,'Alice Analyst','user',$6::text[],'active')`,
		identityRef, scopeID, fmt.Sprintf("identity-%d", stamp), domainRef, fmt.Sprintf("alice-%d@example.test", stamp),
		marshalStringArray([]string{"Domain Admins"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(identityRef, "Alice Analyst")

	serviceRef := insertRef(AssetPlaneIntranet, "service", fmt.Sprintf("service-%d", stamp))
	if _, err := d.Exec(`INSERT INTO intranet_services(ref_id,owner_scope_id,host_ref_id,service_key,sub_type,transport,port,protocol,service_name,product,version,status)
VALUES($1,$2,$3,$4,'network_service','tcp',445,'smb','SMB','Samba','4.19','active')`,
		serviceRef, scopeID, hostRef, fmt.Sprintf("service-%d", stamp)); err != nil {
		t.Fatal(err)
	}
	assertSearch(serviceRef, "SMB")

	appRef := insertRef(AssetPlaneIntranet, "app", fmt.Sprintf("app-%d", stamp))
	if _, err := d.Exec(`INSERT INTO intranet_apps(ref_id,owner_scope_id,app_key,name,url,host_ref_id,sub_type,tech_stack,status)
VALUES($1,$2,$3,'Intranet Portal','https://portal.example.test',$4,'internal_web',$5::text[],'active')`,
		appRef, scopeID, fmt.Sprintf("app-%d", stamp), hostRef, marshalStringArray([]string{"Nginx", "Java"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(appRef, "Intranet Portal")

	endpointRef := insertRef(AssetPlaneIntranet, "endpoint", fmt.Sprintf("endpoint-%d", stamp))
	if _, err := d.Exec(`INSERT INTO intranet_endpoints(ref_id,owner_scope_id,app_ref_id,endpoint_key,url,path,method,status)
VALUES($1,$2,$3,$4,'https://portal.example.test/api/login','/api/login','POST','active')`,
		endpointRef, scopeID, appRef, fmt.Sprintf("endpoint-%d", stamp)); err != nil {
		t.Fatal(err)
	}
	assertSearch(endpointRef, "POST")

	// Cloud branches.
	tenantRef := insertRef(AssetPlaneCloud, "aad_tenant", fmt.Sprintf("tenant-%d", stamp))
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id,owner_scope_id,tenant_id,display_name,verified_domains,sync_status)
VALUES($1,$2,$3,'Northstar Group',$4::text[],'ready')`,
		tenantRef, scopeID, fmt.Sprintf("tenant-%d", stamp), marshalStringArray([]string{"northstar.test"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(tenantRef, "Northstar Group")

	cloudIdentityRef := insertRef(AssetPlaneCloud, "identity_principal", fmt.Sprintf("cloud-id-%d", stamp))
	if _, err := d.Exec(`INSERT INTO cloud_identities(ref_id,owner_scope_id,cloud_tenant_ref_id,object_id,identity_kind,origin,upn,display_name,roles,pim_state,status)
VALUES($1,$2,$3,$4,'user','ad_synced',$5,'Cloud Alice',$6::text[],'eligible','active')`,
		cloudIdentityRef, scopeID, tenantRef, fmt.Sprintf("cloud-id-%d", stamp),
		fmt.Sprintf("cloud-alice-%d@example.test", stamp), marshalStringArray([]string{"Global Administrator"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(cloudIdentityRef, "Cloud Alice")

	cloudAppRef := insertRef(AssetPlaneCloud, "app_sp", fmt.Sprintf("cloud-app-%d", stamp))
	if _, err := d.Exec(`INSERT INTO cloud_applications(ref_id,owner_scope_id,cloud_tenant_ref_id,app_id,display_name,registration_object_id,service_principal_id,app_sub_type,publisher,consent_state,status)
VALUES($1,$2,$3,$4,'Payments API','reg-1','sp-1','web','Contoso','admin_consented','active')`,
		cloudAppRef, scopeID, tenantRef, fmt.Sprintf("cloud-app-%d", stamp)); err != nil {
		t.Fatal(err)
	}
	assertSearch(cloudAppRef, "Payments API")

	cloudDeviceRef := insertRef(AssetPlaneCloud, "device", fmt.Sprintf("cloud-device-%d", stamp))
	if _, err := d.Exec(`INSERT INTO cloud_devices(ref_id,owner_scope_id,cloud_tenant_ref_id,device_id,display_name,hostname,ip_addresses,join_type,management_state,compliance_state,status)
VALUES($1,$2,$3,$4,'LAPTOP-01','laptop-01',$5::text[],'entra_hybrid','managed','compliant','active')`,
		cloudDeviceRef, scopeID, tenantRef, fmt.Sprintf("cloud-device-%d", stamp), marshalStringArray([]string{"10.20.4.21"})); err != nil {
		t.Fatal(err)
	}
	assertSearch(cloudDeviceRef, "LAPTOP-01")
}

func int64FromQuery(t *testing.T, d *DB, query string, args ...any) int64 {
	t.Helper()
	var out int64
	if err := d.QueryRow(query, args...).Scan(&out); err != nil {
		t.Fatalf("query scalar int64: %v", err)
	}
	return out
}

func containsJSON(b []byte, needle string) bool {
	return strings.Contains(string(b), needle)
}
