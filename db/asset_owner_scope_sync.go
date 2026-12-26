package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// refScopeSyncTable names one table that carries owner_scope_id and can be
// addressed by asset_refs.id values. Rows matching any RefColumns entry are
// considered owned by the moved ref(s) and follow them when the ref moves.
type refScopeSyncTable struct {
	Table      string
	RefColumns []string
	UpdatedAt  bool
}

// refScopeSyncRegistry is the single source of truth for rows that follow a
// ref when its owner scope changes. It is shared by intranet/cloud
// ReassignOwner, external explicit ownership and attribution recompute.
// Every table with an owner_scope_id column must be listed here or in
// refScopeNonRefTables; TestRefScopeSyncRegistryCoversSchema enforces that.
var refScopeSyncRegistry = []refScopeSyncTable{
	{Table: "asset_refs", RefColumns: []string{"id"}, UpdatedAt: true},
	{Table: "asset_observations", RefColumns: []string{"asset_ref_id"}},
	{Table: "asset_identifiers", RefColumns: []string{"asset_ref_id"}, UpdatedAt: true},
	{Table: "asset_field_claims", RefColumns: []string{"asset_ref_id"}, UpdatedAt: true},
	{Table: "asset_candidates", RefColumns: []string{"resolved_ref_id"}, UpdatedAt: true},
	{Table: "asset_collection_gaps", RefColumns: []string{"asset_ref_id"}, UpdatedAt: true},

	{Table: "intranet_hosts", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "intranet_host_addresses", RefColumns: []string{"host_ref_id"}, UpdatedAt: true},
	{Table: "intranet_identities", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "intranet_services", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "intranet_apps", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "intranet_endpoints", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "intranet_nat_views", RefColumns: []string{"host_ref_id"}, UpdatedAt: true},
	{Table: "host_directory_bindings", RefColumns: []string{"host_ref_id"}, UpdatedAt: true},
	{Table: "ad_forests", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "ad_domains", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "ad_acl_entries", RefColumns: []string{"domain_ref_id", "object_ref_id", "trustee_ref_id"}, UpdatedAt: true},
	{Table: "ad_gpos", RefColumns: []string{"domain_ref_id"}, UpdatedAt: true},
	{Table: "ad_ous", RefColumns: []string{"domain_ref_id"}, UpdatedAt: true},
	{Table: "adcs_authorities", RefColumns: []string{"domain_ref_id"}, UpdatedAt: true},
	{Table: "adcs_templates", RefColumns: []string{"domain_ref_id"}, UpdatedAt: true},

	{Table: "cloud_tenants", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "cloud_identities", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "cloud_applications", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "cloud_devices", RefColumns: []string{"ref_id"}, UpdatedAt: true},
	{Table: "cloud_app_permission_grants", RefColumns: []string{"cloud_tenant_ref_id", "app_ref_id"}, UpdatedAt: true},
	{Table: "cloud_conditional_access_policies", RefColumns: []string{"cloud_tenant_ref_id"}, UpdatedAt: true},
	{Table: "cloud_external_tenants", RefColumns: []string{"cloud_tenant_ref_id"}, UpdatedAt: true},
	{Table: "cloud_federation_configs", RefColumns: []string{"cloud_tenant_ref_id"}, UpdatedAt: true},
	{Table: "cloud_intune_records", RefColumns: []string{"cloud_tenant_ref_id", "device_ref_id"}, UpdatedAt: true},
	{Table: "cloud_pim_assignments", RefColumns: []string{"cloud_tenant_ref_id", "principal_ref_id"}, UpdatedAt: true},
	{Table: "cloud_rbac_assignments", RefColumns: []string{"cloud_tenant_ref_id", "principal_ref_id"}, UpdatedAt: true},
}

// refScopeNonRefTables lists owner_scope_id tables that intentionally do not
// follow a ref through syncRefOwnerScopeTx. network_scopes are reconciled by
// reconcileMovedHostNetworkScopesTx, relations use a dedicated delete/update
// rule inside syncRefOwnerScopeTx, and the remaining tables are per-scope
// envelopes or sources without a ref key.
var refScopeNonRefTables = map[string]string{
	"network_scopes":                  "reconciled by reconcileMovedHostNetworkScopesTx",
	"asset_relations":                 "handled by syncRefOwnerScopeTx with cross-scope deletion",
	"asset_ingest_batches":            "per-scope ingestion envelope without a ref key",
	"asset_ingest_snapshots":          "per-scope ingestion envelope without a ref key",
	"asset_plane_sources":             "per-scope source configuration without a ref key",
	"company_asset_snapshot_entities": "immutable snapshot facts; ownership is frozen at capture time",
	"asset_gap_refresh_state":         "per-scope refresh coalescing state keyed by (owner_scope_id, plane), not a ref row",
}

// syncRefOwnerScopeTx rewrites every owner_scope_id row belonging to the moved
// refs to targetScopeID. Relations follow the plane move rule: a relation whose
// both ends moved is reassigned, a relation with only one end in the moved set
// is deleted (and counted as dropped). Callers own the transaction.
func syncRefOwnerScopeTx(tx *sql.Tx, movedIDs []int64, targetScopeID int64) (int64, error) {
	if len(movedIDs) == 0 {
		return 0, nil
	}
	movedArray := marshalInt64Array(movedIDs)
	for _, target := range refScopeSyncRegistry {
		conds := make([]string, len(target.RefColumns))
		for i, column := range target.RefColumns {
			conds[i] = column + " = ANY($2::bigint[])"
		}
		set := "owner_scope_id=$1"
		if target.UpdatedAt {
			set += ", updated_at=now()"
		}
		query := "UPDATE " + target.Table + " SET " + set + " WHERE (" + strings.Join(conds, " OR ") + ")"
		if _, err := tx.Exec(query, targetScopeID, movedArray); err != nil {
			return 0, fmt.Errorf("sync owner scope %s: %w", target.Table, err)
		}
	}
	relRes, err := tx.Exec(`
		DELETE FROM asset_relations
		WHERE (from_ref_id = ANY($1::bigint[]) OR to_ref_id = ANY($1::bigint[]))
		  AND NOT (from_ref_id = ANY($1::bigint[]) AND to_ref_id = ANY($1::bigint[]))`, movedArray)
	if err != nil {
		return 0, err
	}
	dropped, _ := relRes.RowsAffected()
	if _, err := tx.Exec(`
		UPDATE asset_relations
		SET owner_scope_id=$1, updated_at=now()
		WHERE from_ref_id = ANY($2::bigint[]) AND to_ref_id = ANY($2::bigint[])`, targetScopeID, movedArray); err != nil {
		return 0, err
	}
	return dropped, nil
}

// refScopeMismatchPredicate builds the OR-ed EXISTS list used to find external
// refs whose owned rows still point at a previous owner scope.
func refScopeMismatchPredicate() string {
	parts := make([]string, 0, len(refScopeSyncRegistry)+1)
	for _, target := range refScopeSyncRegistry {
		if target.Table == "asset_refs" {
			continue
		}
		conds := make([]string, len(target.RefColumns))
		for i, column := range target.RefColumns {
			conds[i] = "t." + column + " = r.id"
		}
		parts = append(parts, fmt.Sprintf(
			"EXISTS (SELECT 1 FROM %s t WHERE (%s) AND t.owner_scope_id <> r.owner_scope_id)",
			target.Table, strings.Join(conds, " OR ")))
	}
	parts = append(parts, `EXISTS (SELECT 1 FROM asset_relations t
		WHERE (t.from_ref_id = r.id OR t.to_ref_id = r.id) AND t.owner_scope_id <> r.owner_scope_id)`)
	return strings.Join(parts, " OR ")
}

// reconcileRefScopesAfterAttributionTx aligns every owned row with the owner
// scope recorded on its external asset_refs row after attribution recompute
// changed assets.company_id. The external ref trigger already moved
// asset_refs.owner_scope_id, so refs with stale child rows are the ones that
// need the shared sync.
func reconcileRefScopesAfterAttributionTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT r.id, r.owner_scope_id FROM asset_refs r
		WHERE r.plane='external' AND (` + refScopeMismatchPredicate() + `)`)
	if err != nil {
		return err
	}
	byScope := map[int64][]int64{}
	for rows.Next() {
		var refID, scopeID int64
		if err := rows.Scan(&refID, &scopeID); err != nil {
			rows.Close()
			return err
		}
		byScope[scopeID] = append(byScope[scopeID], refID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for scopeID, refIDs := range byScope {
		if _, err := syncRefOwnerScopeTx(tx, refIDs, scopeID); err != nil {
			return err
		}
	}
	return nil
}
