package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestReassignExternalOwnerSyncsScopesAndSurvivesRecompute(t *testing.T) {
	d, err := Open(scratchDSN(t, "external_owner_reassign"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	cs := d.Companies()
	as := d.Assets()
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()

	targetCompany, _, err := cs.UpsertCompany(fmt.Sprintf("Owner Target %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	scopeCompany, _, err := cs.UpsertCompany(fmt.Sprintf("Owner Scope Rule %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = cs.DeleteCompanyWithAssets(targetCompany, true)
		_, _ = cs.DeleteCompanyWithAssets(scopeCompany, true)
	})
	targetScope, err := store.ResolveOwnerScope("", targetCompany, false)
	if err != nil {
		t.Fatal(err)
	}
	ruleScope, err := store.ResolveOwnerScope("", scopeCompany, false)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}

	rootDomain := fmt.Sprintf("owner-target-%d.test", stamp)
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		rootDomain, "a."+rootDomain).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	otherRoot := fmt.Sprintf("owner-other-%d.test", stamp)
	var otherAssetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		otherRoot, "b."+otherRoot).Scan(&otherAssetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE id = ANY($1::bigint[])`, marshalInt64Array([]int64{assetID, otherAssetID}))
	})
	var refID, otherRefID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, otherAssetID).Scan(&otherRefID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id, method) VALUES ($1,$2,'scan','s1','http')`, unassigned.ID, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_identifiers(owner_scope_id, asset_ref_id, plane, kind, namespace, scope_key, value_key, strength) VALUES ($1,$2,'external','hostname','dns','',$3,'stable')`, unassigned.ID, refID, "a."+rootDomain); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, value) VALUES ($1,$2,'title','scan','s1','"x"'::jsonb)`, unassigned.ID, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id) VALUES ($1,$2,$3,'resolves_to','test','rel-owner')`, unassigned.ID, refID, otherRefID); err != nil {
		t.Fatal(err)
	}

	dropped, err := as.ReassignExternalOwner(assetID, targetCompany, targetScope.ID, "tester", "cleanup")
	if err != nil {
		t.Fatalf("reassign: %v", err)
	}
	if dropped != 1 {
		t.Fatalf("dropped relations = %d, want 1", dropped)
	}
	var companyID *int64
	var source string
	if err := d.QueryRow(`SELECT company_id, company_source FROM assets WHERE id=$1`, assetID).Scan(&companyID, &source); err != nil {
		t.Fatal(err)
	}
	if companyID == nil || *companyID != targetCompany || source != "explicit" {
		t.Fatalf("asset owner = %v/%s, want %d/explicit", companyID, source, targetCompany)
	}
	for _, query := range []string{
		`SELECT owner_scope_id FROM asset_refs WHERE id=$1`,
		`SELECT owner_scope_id FROM asset_observations WHERE asset_ref_id=$1 LIMIT 1`,
		`SELECT owner_scope_id FROM asset_identifiers WHERE asset_ref_id=$1 LIMIT 1`,
		`SELECT owner_scope_id FROM asset_field_claims WHERE asset_ref_id=$1 LIMIT 1`,
	} {
		var owner int64
		if err := d.QueryRow(query, refID).Scan(&owner); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if owner != targetScope.ID {
			t.Fatalf("%s owner = %d, want %d", query, owner, targetScope.ID)
		}
	}
	var relations int
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1`, refID).Scan(&relations); err != nil {
		t.Fatal(err)
	}
	if relations != 0 {
		t.Fatalf("cross-scope relations left = %d", relations)
	}
	var auditDetail string
	if err := d.QueryRow(`SELECT detail::text FROM asset_scope_audit WHERE action='asset_owner_reassign' AND entity_ref_id=$1 ORDER BY id DESC LIMIT 1`, refID).Scan(&auditDetail); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{`"dropped_relations": 1`, `"reason": "cleanup"`, `"company_source": "explicit"`} {
		if !strings.Contains(auditDetail, needle) {
			t.Fatalf("audit detail %s missing %s", auditDetail, needle)
		}
	}
	// Idempotent repeat is a no-op.
	if again, err := as.ReassignExternalOwner(assetID, targetCompany, targetScope.ID, "tester", "cleanup"); err != nil || again != 0 {
		t.Fatalf("repeat reassign = %d, %v", again, err)
	}

	// A scope rule pointing at another company must not revert explicit ownership.
	if _, _, _, errs := cs.AddScope(scopeCompany, []string{rootDomain}, "test", true); len(errs) > 0 {
		t.Fatalf("add scope: %v", errs)
	}
	if err := cs.RecomputeAttribution(); err != nil {
		t.Fatalf("recompute: %v", err)
	}
	if err := d.QueryRow(`SELECT company_id, company_source FROM assets WHERE id=$1`, assetID).Scan(&companyID, &source); err != nil {
		t.Fatal(err)
	}
	if companyID == nil || *companyID != targetCompany || source != "explicit" {
		t.Fatalf("explicit owner reverted to %v/%s", companyID, source)
	}
	var refScope int64
	if err := d.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE id=$1`, refID).Scan(&refScope); err != nil {
		t.Fatal(err)
	}
	if refScope != targetScope.ID {
		t.Fatalf("ref scope after recompute = %d, want %d", refScope, targetScope.ID)
	}
	_ = ruleScope
}
