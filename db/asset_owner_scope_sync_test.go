package db

import (
	"fmt"
	"testing"
	"time"
)

func TestRefScopeSyncRegistryCoversSchema(t *testing.T) {
	d, err := Open(scratchDSN(t, "owner_scope_sync_registry"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	columns := map[string]map[string]bool{}
	rows, err := d.Query(`SELECT table_name, column_name FROM information_schema.columns WHERE table_schema='public'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if columns[table] == nil {
			columns[table] = map[string]bool{}
		}
		columns[table][column] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()

	registered := map[string]bool{}
	for _, target := range refScopeSyncRegistry {
		if registered[target.Table] {
			t.Errorf("table %s registered twice", target.Table)
		}
		registered[target.Table] = true
		if len(columns[target.Table]) == 0 {
			t.Errorf("registry table %s does not exist", target.Table)
			continue
		}
		if !columns[target.Table]["owner_scope_id"] {
			t.Errorf("registry table %s has no owner_scope_id column", target.Table)
		}
		for _, column := range target.RefColumns {
			if !columns[target.Table][column] {
				t.Errorf("registry table %s has no ref column %s", target.Table, column)
			}
		}
	}
	for table := range refScopeNonRefTables {
		if !columns[table]["owner_scope_id"] {
			t.Errorf("non-ref table %s has no owner_scope_id column", table)
		}
		if registered[table] {
			t.Errorf("table %s is both registered and listed as non-ref", table)
		}
	}
	for table, cols := range columns {
		if !cols["owner_scope_id"] {
			continue
		}
		if registered[table] {
			continue
		}
		if _, ok := refScopeNonRefTables[table]; ok {
			continue
		}
		t.Errorf("table %s has owner_scope_id but is missing from refScopeSyncRegistry / refScopeNonRefTables", table)
	}
	if cols := columns["asset_entry_scores"]; cols["owner_scope_id"] {
		t.Error("asset_entry_scores unexpectedly has owner_scope_id")
	}
}

func TestRecomputeAttributionSyncsExternalRefScopes(t *testing.T) {
	d, err := Open(scratchDSN(t, "recompute_scope_sync"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	cs := d.Companies()
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()

	companyID, _, err := cs.UpsertCompany(fmt.Sprintf("Attrib Sync %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = cs.DeleteCompanyWithAssets(companyID, true) })
	companyScope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}

	rootDomain := fmt.Sprintf("sync-%d.test", stamp)
	otherRoot := fmt.Sprintf("sync-other-%d.test", stamp)
	var assetID, otherAssetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		rootDomain, "h."+rootDomain).Scan(&assetID); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_source) VALUES ('subdomain', $1, $2, 'scope') RETURNING id`,
		otherRoot, "o."+otherRoot).Scan(&otherAssetID); err != nil {
		t.Fatalf("insert other asset: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE id = ANY($1::bigint[])`, marshalInt64Array([]int64{assetID, otherAssetID}))
	})

	var refID, otherRefID, refScope, otherScope int64
	if err := d.QueryRow(`SELECT id, owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID, &refScope); err != nil {
		t.Fatalf("external ref: %v", err)
	}
	if err := d.QueryRow(`SELECT id, owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1`, otherAssetID).Scan(&otherRefID, &otherScope); err != nil {
		t.Fatalf("other external ref: %v", err)
	}
	if refScope != unassigned.ID || otherScope != unassigned.ID {
		t.Fatalf("fresh refs scopes = %d/%d, want unassigned %d", refScope, otherScope, unassigned.ID)
	}

	// Rows written while the asset was unassigned must follow it into the company.
	if _, err := d.Exec(`
		INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id, method)
		VALUES ($1,$2,'scan','scan-a','http')`, unassigned.ID, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
		INSERT INTO asset_identifiers(owner_scope_id, asset_ref_id, plane, kind, namespace, scope_key, value_key, strength)
		VALUES ($1,$2,'external','hostname','dns','',$3,'stable')`, unassigned.ID, refID, "h."+rootDomain); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
		INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, value)
		VALUES ($1,$2,'title','scan','scan-a','"hello"'::jsonb)`, unassigned.ID, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
		INSERT INTO asset_candidates(owner_scope_id, plane, kind, candidate_key, resolved_ref_id, state)
		VALUES ($1,'external','subdomain',$2,$3,'promoted')`, unassigned.ID, "cand-"+rootDomain, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
		INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id)
		VALUES ($1,$2,$3,'resolves_to','test','rel-a')`, unassigned.ID, refID, otherRefID); err != nil {
		t.Fatal(err)
	}

	if _, _, _, errs := cs.AddScope(companyID, []string{rootDomain}, "test", true); len(errs) > 0 {
		t.Fatalf("add scope: %v", errs)
	}
	if err := cs.RecomputeAttribution(); err != nil {
		t.Fatalf("recompute: %v", err)
	}
	checkScope := func(label string, want int64) {
		t.Helper()
		checks := []struct {
			name  string
			query string
		}{
			{"asset_ref", `SELECT owner_scope_id FROM asset_refs WHERE id=$1`},
			{"observation", `SELECT owner_scope_id FROM asset_observations WHERE asset_ref_id=$1 LIMIT 1`},
			{"identifier", `SELECT owner_scope_id FROM asset_identifiers WHERE asset_ref_id=$1 LIMIT 1`},
			{"field_claim", `SELECT owner_scope_id FROM asset_field_claims WHERE asset_ref_id=$1 LIMIT 1`},
			{"candidate", `SELECT owner_scope_id FROM asset_candidates WHERE resolved_ref_id=$1 LIMIT 1`},
		}
		for _, check := range checks {
			var owner int64
			if err := d.QueryRow(check.query, refID).Scan(&owner); err != nil {
				t.Fatalf("%s %s: %v", label, check.name, err)
			}
			if owner != want {
				t.Fatalf("%s %s owner = %d, want %d", label, check.name, owner, want)
			}
		}
	}
	checkScope("attributed", companyScope.ID)
	var attributed *int64
	if err := d.QueryRow(`SELECT company_id FROM assets WHERE id=$1`, assetID).Scan(&attributed); err != nil {
		t.Fatal(err)
	}
	if attributed == nil || *attributed != companyID {
		t.Fatalf("attributed company = %v, want %d", attributed, companyID)
	}
	var relationRows int
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 AND to_ref_id=$2`, refID, otherRefID).Scan(&relationRows); err != nil {
		t.Fatal(err)
	}
	if relationRows != 0 {
		t.Fatalf("cross-scope relation rows = %d, want 0", relationRows)
	}
	var otherAfter int64
	if err := d.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE id=$1`, otherRefID).Scan(&otherAfter); err != nil {
		t.Fatal(err)
	}
	if otherAfter != unassigned.ID {
		t.Fatalf("unrelated ref scope = %d, want unassigned %d", otherAfter, unassigned.ID)
	}

	// Removing the scope rule returns the asset and every owned row to unassigned.
	if _, err := d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID); err != nil {
		t.Fatal(err)
	}
	if err := cs.RecomputeAttribution(); err != nil {
		t.Fatalf("recompute back: %v", err)
	}
	checkScope("unattributed", unassigned.ID)
}
