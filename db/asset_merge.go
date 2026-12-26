package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Auditable ref -> ref merge for the intranet / cloud resource planes.
//
// The engine is deliberately closed: every foreign key that can reach
// asset_refs(id) is discovered from the live catalog on each run and must be
// covered by a handler in assetMergeRegistry. Unknown shapes fail the whole
// operation instead of falling back to a generic UPDATE.

var (
	ErrAssetMergeUnsupportedTable = errors.New("asset_merge_unsupported_table")
	ErrAssetMergeSameRef          = errors.New("asset_merge_same_ref")
	ErrAssetMergeSourceMerged     = errors.New("asset_merge_source_already_merged")
	ErrAssetMergeCycle            = errors.New("asset_merge_target_cycle")
	ErrAssetMergeKindMismatch     = errors.New("asset_merge_kind_mismatch")
	ErrAssetMergeScopeMismatch    = errors.New("asset_merge_scope_mismatch")
	ErrAssetMergeReasonRequired   = errors.New("asset_merge_reason_required")
	ErrAssetMergeInvalidChoice    = errors.New("asset_merge_invalid_choice")
	ErrAssetMergeObjectConflict   = errors.New("asset_merge_object_key_conflict")
	ErrAssetMergeArchived         = errors.New("asset_merge_archived")
)

const assetMergeReasonMaxRunes = 500

type AssetMergeRefSummary struct {
	RefID int64  `json:"ref_id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

type AssetMergeFieldConflict struct {
	Table       string `json:"table"`
	Field       string `json:"field"`
	SourceValue any    `json:"source_value"`
	TargetValue any    `json:"target_value"`
	Suggested   string `json:"suggested"`
}

type AssetMergeTableReport struct {
	Table      string                    `json:"table"`
	Category   string                    `json:"category"`
	Rebound    int                       `json:"rebound"`
	Merged     int                       `json:"merged"`
	Superseded int                       `json:"superseded"`
	Deleted    int                       `json:"deleted"`
	Preserved  int                       `json:"preserved"`
	Conflicts  []AssetMergeFieldConflict `json:"conflicts,omitempty"`
}

type AssetMergeTotals struct {
	Rebound    int `json:"rebound"`
	Merged     int `json:"merged"`
	Superseded int `json:"superseded"`
	Deleted    int `json:"deleted"`
	Preserved  int `json:"preserved"`
}

type AssetMergeReport struct {
	Plane                string                  `json:"plane"`
	Source               AssetMergeRefSummary    `json:"source"`
	Target               AssetMergeRefSummary    `json:"target"`
	RequestedTargetRefID int64                   `json:"requested_target_ref_id"`
	RawTargetRefID       int64                   `json:"raw_target_ref_id"`
	ChainResolved        bool                    `json:"chain_resolved"`
	MergedRefs           []int64                 `json:"merged_refs"`
	Tables               []AssetMergeTableReport `json:"tables"`
	Totals               AssetMergeTotals        `json:"totals"`
	DryRun               bool                    `json:"dry_run"`
	Reason               string                  `json:"reason,omitempty"`
	Actor                string                  `json:"actor,omitempty"`
}

type AssetMergeRequest struct {
	SourceRefID  int64             `json:"source_ref_id"`
	TargetRefID  int64             `json:"target_ref_id"`
	FieldChoices map[string]string `json:"field_choices"`
	Reason       string            `json:"reason"`
	Actor        string            `json:"-"`
}

// ---------------------------------------------------------------------------
// Registry
// ---------------------------------------------------------------------------

type assetMergeStrategy string

const (
	mergeStrategyRebind       assetMergeStrategy = "rebind"
	mergeStrategyObject       assetMergeStrategy = "object"
	mergeStrategyObservations assetMergeStrategy = "observations"
	mergeStrategyRelations    assetMergeStrategy = "relations"
	mergeStrategyIdentifiers  assetMergeStrategy = "identifiers"
	mergeStrategyFieldClaims  assetMergeStrategy = "field_claims"
	mergeStrategyEntryScores  assetMergeStrategy = "entry_scores"
	mergeStrategyCandidates   assetMergeStrategy = "candidates"
	mergeStrategyAudit        assetMergeStrategy = "audit"
	mergeStrategySideEffect   assetMergeStrategy = "side_effect"
)

type assetMergeConflictKind int

const (
	mergeConflictNone assetMergeConflictKind = iota
	mergeConflictDropSourceRow
	mergeConflictMergeTimestamps
	mergeConflictCascadeRef
)

type assetMergeConflictRule struct {
	Kind assetMergeConflictKind
	// Keys are the remaining columns of the unique index that contains the
	// rewritten column (owner_scope_id is always identical and omitted).
	Keys []string
}

type assetMergeTableSpec struct {
	Strategy assetMergeStrategy
	Conflict map[string]assetMergeConflictRule
}

func dropRule(keys ...string) assetMergeConflictRule {
	return assetMergeConflictRule{Kind: mergeConflictDropSourceRow, Keys: keys}
}
func cascadeRule(keys ...string) assetMergeConflictRule {
	return assetMergeConflictRule{Kind: mergeConflictCascadeRef, Keys: keys}
}

var assetMergeRegistry = map[string]assetMergeTableSpec{
	"asset_refs": {Strategy: mergeStrategyObject},
	"ad_acl_entries": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"domain_ref_id": dropRule("object_dn", "trustee_sid", "access_type", "access_mask", "inherited"),
	}},
	"ad_domains":       {Strategy: mergeStrategyObject},
	"ad_forests":       {Strategy: mergeStrategyObject},
	"ad_gpos":          {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{"domain_ref_id": dropRule("gpo_key")}},
	"ad_ous":           {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{"domain_ref_id": dropRule("ou_key")}},
	"adcs_authorities": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{"domain_ref_id": dropRule("authority_key")}},
	"adcs_templates":   {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{"domain_ref_id": dropRule("template_key")}},
	"asset_candidates": {Strategy: mergeStrategyCandidates},
	"asset_collection_gaps": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("plane", "gap_code"),
	}},
	"asset_entry_business_impact":   {Strategy: mergeStrategySideEffect},
	"asset_entry_priority_feedback": {Strategy: mergeStrategySideEffect},
	"asset_entry_score_shadow": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("entry_kind", "entry_key", "model_version"),
	}},
	"asset_entry_scores":        {Strategy: mergeStrategyEntryScores},
	"asset_entry_shadow_scores": {Strategy: mergeStrategySideEffect},
	"asset_field_claims":        {Strategy: mergeStrategyFieldClaims},
	"asset_identifiers":         {Strategy: mergeStrategyIdentifiers},
	"asset_ingest_items":        {Strategy: mergeStrategyRebind},
	"asset_observations":        {Strategy: mergeStrategyObservations},
	"asset_relations":           {Strategy: mergeStrategyRelations},
	"asset_scope_audit":         {Strategy: mergeStrategyAudit},
	"cloud_app_permission_grants": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("grant_key"),
	}},
	"cloud_applications": {Strategy: mergeStrategyObject, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": cascadeRule("app_id"),
	}},
	"cloud_conditional_access_policies": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("policy_id"),
	}},
	"cloud_devices": {Strategy: mergeStrategyObject, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": cascadeRule("device_id"),
	}},
	"cloud_external_tenants": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("external_tenant_id"),
	}},
	"cloud_federation_configs": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("config_kind", "identifier"),
	}},
	"cloud_identities": {Strategy: mergeStrategyObject, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": cascadeRule("object_id"),
	}},
	"cloud_intune_records": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("managed_device_id"),
	}},
	"cloud_pim_assignments": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("principal_object_id", "role_definition_id", "assignment_type", "scope"),
	}},
	"cloud_rbac_assignments": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"cloud_tenant_ref_id": dropRule("assignment_key"),
	}},
	"cloud_tenants": {Strategy: mergeStrategyObject},
	"exploration_asset_refs": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("node_id"),
	}},
	"finding_asset_refs": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("finding_id"),
	}},
	"host_directory_bindings": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"host_ref_id": {Kind: mergeConflictMergeTimestamps, Keys: []string{"binding_kind", "target_key"}},
	}},
	"intranet_apps": {Strategy: mergeStrategyObject},
	"intranet_endpoints": {Strategy: mergeStrategyObject, Conflict: map[string]assetMergeConflictRule{
		"app_ref_id": cascadeRule("endpoint_key"),
	}},
	"intranet_host_addresses": {Strategy: mergeStrategyRebind},
	"intranet_hosts":          {Strategy: mergeStrategyObject},
	"intranet_identities":     {Strategy: mergeStrategyObject},
	"intranet_nat_views":      {Strategy: mergeStrategyRebind},
	"intranet_services": {Strategy: mergeStrategyObject, Conflict: map[string]assetMergeConflictRule{
		"host_ref_id": cascadeRule("service_key"),
	}},
	"resource_ref_assets": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": {Kind: mergeConflictDropSourceRow},
	}},
	"risk_intel_matches": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("cve_id"),
	}},
	"risk_intel_finding_links": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("match_id", "finding_id"),
	}},
	"risk_intel_match_events":    {Strategy: mergeStrategyAudit},
	"risk_review_suggestions":    {Strategy: mergeStrategyRebind},
	"risk_validation_jobs":       {Strategy: mergeStrategyRebind},
	"risk_verification_requests": {Strategy: mergeStrategyRebind},
	"scan_import_items":          {Strategy: mergeStrategyRebind},
	"task_asset_refs": {Strategy: mergeStrategyRebind, Conflict: map[string]assetMergeConflictRule{
		"asset_ref_id": dropRule("task_id", "role"),
	}},
}

// assetMergeObjectUniqueKeys lists the unique index columns (minus the
// ref_id primary key) of every ref-identity object table. They are used to
// refuse moving a source object row onto a target that would collide with a
// third row.
var assetMergeObjectUniqueKeys = map[string][]string{
	"ad_domains":          {"owner_scope_id", "domain_key"},
	"ad_forests":          {"owner_scope_id", "forest_key"},
	"cloud_applications":  {"cloud_tenant_ref_id", "app_id"},
	"cloud_devices":       {"cloud_tenant_ref_id", "device_id"},
	"cloud_identities":    {"cloud_tenant_ref_id", "object_id"},
	"cloud_tenants":       {"owner_scope_id", "tenant_id"},
	"intranet_apps":       {"owner_scope_id", "app_key"},
	"intranet_endpoints":  {"app_ref_id", "endpoint_key"},
	"intranet_hosts":      {"owner_scope_id", "host_key"},
	"intranet_identities": {"owner_scope_id", "identity_key"},
	"intranet_services":   {"host_ref_id", "service_key"},
}

func assetMergeObjectTable(plane, kind string) string {
	if table, ok := detailTable(plane, kind); ok {
		return table
	}
	if plane == AssetPlaneIntranet && kind == "ad_forest" {
		return "ad_forests"
	}
	return ""
}

func assetMergeCategory(strategy assetMergeStrategy) string {
	switch strategy {
	case mergeStrategyObject:
		return "object"
	case mergeStrategyAudit:
		return "audit"
	case mergeStrategySideEffect:
		return "side_effect"
	default:
		return "reference"
	}
}

// ---------------------------------------------------------------------------
// Live graph discovery
// ---------------------------------------------------------------------------

type assetMergeEdge struct {
	Table     string
	Column    string
	RefTable  string
	RefColumn string
}

func (e assetMergeEdge) key() string { return e.Table + "." + e.Column }

// discoverAssetMergeGraph enumerates every foreign key in the current schema
// and returns the transitive closure rooted at asset_refs(id). The asset_refs
// self reference (merged_into_ref_id) is part of the merge marker itself and
// is excluded.
func discoverAssetMergeGraph(ctx context.Context, tx *sql.Tx) (all []assetMergeEdge, closure []assetMergeEdge, closureTables []string, err error) {
	rows, err := tx.QueryContext(ctx, `
SELECT child.relname, att.attname, parent.relname, patt.attname
FROM pg_constraint con
JOIN pg_class child ON child.oid = con.conrelid
JOIN pg_class parent ON parent.oid = con.confrelid
JOIN pg_namespace n ON n.oid = child.relnamespace
JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS ck(attnum, ord) ON TRUE
JOIN LATERAL unnest(con.confkey) WITH ORDINALITY AS fk(attnum, ord) ON fk.ord = ck.ord
JOIN pg_attribute att ON att.attrelid = con.conrelid AND att.attnum = ck.attnum
JOIN pg_attribute patt ON patt.attrelid = con.confrelid AND patt.attnum = fk.attnum
WHERE con.contype = 'f'
  AND n.nspname = current_schema()
  AND child.relname <> 'asset_refs'
ORDER BY child.relname, att.attname, parent.relname, patt.attname`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e assetMergeEdge
		if err := rows.Scan(&e.Table, &e.Column, &e.RefTable, &e.RefColumn); err != nil {
			return nil, nil, nil, err
		}
		all = append(all, e)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	targets := map[string]bool{"asset_refs.id": true}
	inClosure := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for _, e := range all {
			if targets[e.RefTable+"."+e.RefColumn] && !inClosure[e.key()] {
				inClosure[e.key()] = true
				targets[e.key()] = true
				changed = true
			}
		}
	}
	tableSet := map[string]bool{"asset_refs": true}
	for _, e := range all {
		if inClosure[e.key()] {
			closure = append(closure, e)
			tableSet[e.Table] = true
		}
	}
	for table := range tableSet {
		closureTables = append(closureTables, table)
	}
	sort.Strings(closureTables)
	return all, closure, closureTables, nil
}

// validateAssetMergeRegistry fails closed when the live FK graph contains a
// shape the handler registry does not know about.
func validateAssetMergeRegistry(all, closure []assetMergeEdge, closureTables []string) error {
	inClosure := map[string]bool{}
	for _, e := range closure {
		inClosure[e.key()] = true
	}
	inTables := map[string]bool{}
	for _, t := range closureTables {
		inTables[t] = true
	}
	var missing []string
	seen := map[string]bool{}
	for _, e := range all {
		relevant := inClosure[e.key()] || inTables[e.RefTable]
		if !relevant {
			continue
		}
		if _, ok := assetMergeRegistry[e.Table]; !ok && !seen[e.Table] {
			seen[e.Table] = true
			missing = append(missing, e.Table)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%w: %s", ErrAssetMergeUnsupportedTable, strings.Join(missing, ","))
	}
	for _, t := range closureTables {
		if t == "asset_refs" {
			continue
		}
		if _, ok := assetMergeRegistry[t]; !ok {
			return fmt.Errorf("%w: %s", ErrAssetMergeUnsupportedTable, t)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Run state
// ---------------------------------------------------------------------------

type assetMergeRefRow struct {
	ID         int64
	OwnerScope int64
	Plane      string
	Kind       string
	Name       string
	MergedInto *int64
	ArchivedAt *time.Time
}

type assetMergeColumn struct {
	Name string
	Udt  string
}

type assetMergeRun struct {
	tx           *sql.Tx
	plane        string
	owner        AssetOwnerScope
	ownerScopeID int64
	actor        string
	now          time.Time
	choices      map[string]string
	closure      []assetMergeEdge
	direct       []assetMergeEdge
	childByTable map[string][]assetMergeEdge
	report       map[string]*AssetMergeTableReport
	visited      map[[2]int64]bool
	mergedRefs   []int64
	processed    map[string]bool
	cols         map[string][]assetMergeColumn
}

func newAssetMergeRun(tx *sql.Tx, plane string, owner AssetOwnerScope, actor string, now time.Time, choices map[string]string, closure []assetMergeEdge) (*assetMergeRun, error) {
	run := &assetMergeRun{
		tx: tx, plane: plane, owner: owner, actor: actor, now: now, choices: choices,
		closure: closure, childByTable: map[string][]assetMergeEdge{},
		report: map[string]*AssetMergeTableReport{}, visited: map[[2]int64]bool{},
		processed: map[string]bool{}, cols: map[string][]assetMergeColumn{},
	}
	for _, e := range closure {
		if e.RefTable == "asset_refs" {
			run.direct = append(run.direct, e)
		} else {
			run.childByTable[e.RefTable] = append(run.childByTable[e.RefTable], e)
		}
	}
	sort.Slice(run.direct, func(i, j int) bool { return run.direct[i].key() < run.direct[j].key() })
	return run, nil
}

func (m *assetMergeRun) rep(table string) *AssetMergeTableReport {
	r, ok := m.report[table]
	if !ok {
		spec, known := assetMergeRegistry[table]
		cat := "reference"
		if known {
			cat = assetMergeCategory(spec.Strategy)
		}
		r = &AssetMergeTableReport{Table: table, Category: cat}
		m.report[table] = r
	}
	return r
}

func assetMergeIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func (m *assetMergeRun) loadVisibleRefForUpdate(refID int64) (*assetMergeRefRow, error) {
	args := []any{refID, m.plane}
	pred := appendOwnerScopePredicate("owner_scope_id", m.owner, &args)
	row := &assetMergeRefRow{}
	var merged sql.NullInt64
	var archived sql.NullTime
	err := m.tx.QueryRow(`
SELECT id, owner_scope_id, plane, kind, COALESCE(NULLIF(display_name,''), ref_key), merged_into_ref_id, archived_at
FROM asset_refs
WHERE id=$1 AND plane=$2 AND `+pred+`
FOR UPDATE`, args...).Scan(&row.ID, &row.OwnerScope, &row.Plane, &row.Kind, &row.Name, &merged, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}
	if merged.Valid {
		v := merged.Int64
		row.MergedInto = &v
	}
	row.ArchivedAt = nullTimePtr(archived)
	return row, nil
}

func (m *assetMergeRun) loadRefForUpdate(refID int64) (*assetMergeRefRow, error) {
	row := &assetMergeRefRow{}
	var merged sql.NullInt64
	var archived sql.NullTime
	err := m.tx.QueryRow(`
SELECT id, owner_scope_id, plane, kind, COALESCE(NULLIF(display_name,''), ref_key), merged_into_ref_id, archived_at
FROM asset_refs WHERE id=$1 FOR UPDATE`, refID).Scan(&row.ID, &row.OwnerScope, &row.Plane, &row.Kind, &row.Name, &merged, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}
	if merged.Valid {
		v := merged.Int64
		row.MergedInto = &v
	}
	row.ArchivedAt = nullTimePtr(archived)
	return row, nil
}

// ---------------------------------------------------------------------------
// Public entry points
// ---------------------------------------------------------------------------

// MergePreview executes the merge inside a transaction and rolls it back. It
// performs no lasting writes and returns the same counts, conflicts and
// cascaded refs a real merge would produce.
func (s *AssetPlaneStore) MergePreview(ctx context.Context, plane string, owner AssetOwnerScope, sourceRefID, targetRefID int64) (*AssetMergeReport, error) {
	if plane != AssetPlaneIntranet && plane != AssetPlaneCloud {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	report, err := runAssetMerge(ctx, tx, plane, owner, AssetMergeRequest{
		SourceRefID: sourceRefID, TargetRefID: targetRefID,
	}, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	report.DryRun = true
	return report, nil
}

// Merge performs an auditable ref -> ref merge in one transaction.
func (s *AssetPlaneStore) Merge(ctx context.Context, plane string, owner AssetOwnerScope, req AssetMergeRequest) (*AssetMergeReport, error) {
	if plane != AssetPlaneIntranet && plane != AssetPlaneCloud {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" {
		return nil, ErrAssetMergeReasonRequired
	}
	if runes := []rune(req.Reason); len(runes) > assetMergeReasonMaxRunes {
		req.Reason = string(runes[:assetMergeReasonMaxRunes])
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	report, err := runAssetMerge(ctx, tx, plane, owner, req, now)
	if err != nil {
		return nil, err
	}
	detail := map[string]any{
		"source_ref_id":     report.Source.RefID,
		"target_ref_id":     report.Target.RefID,
		"raw_target_ref_id": report.RawTargetRefID,
		"merged_refs":       report.MergedRefs,
		"totals":            report.Totals,
		"tables":            report.Tables,
		"reason":            req.Reason,
	}
	detailRaw, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
INSERT INTO asset_scope_audit(entity_ref_id, action, actor, detail)
VALUES ($1, 'asset_merge', $2, $3::jsonb)`, report.Target.RefID, req.Actor, string(detailRaw)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	report.Actor = req.Actor
	report.Reason = req.Reason
	return report, nil
}

func runAssetMerge(ctx context.Context, tx *sql.Tx, plane string, owner AssetOwnerScope, req AssetMergeRequest, now time.Time) (*AssetMergeReport, error) {
	if req.SourceRefID <= 0 || req.TargetRefID <= 0 {
		return nil, fmt.Errorf("%w: ref ids must be positive", ErrAssetMergeInvalidChoice)
	}
	all, closure, closureTables, err := discoverAssetMergeGraph(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := validateAssetMergeRegistry(all, closure, closureTables); err != nil {
		return nil, err
	}
	run, err := newAssetMergeRun(tx, plane, owner, req.Actor, now, req.FieldChoices, closure)
	if err != nil {
		return nil, err
	}
	// Lock both endpoints in ascending id order to avoid deadlocks.
	low, high := req.SourceRefID, req.TargetRefID
	if low > high {
		low, high = high, low
	}
	if _, err := run.loadVisibleRefForUpdate(low); err != nil {
		return nil, err
	}
	if high != low {
		if _, err := run.loadVisibleRefForUpdate(high); err != nil {
			return nil, err
		}
	}
	src, err := run.loadVisibleRefForUpdate(req.SourceRefID)
	if err != nil {
		return nil, err
	}
	tgt, err := run.loadVisibleRefForUpdate(req.TargetRefID)
	if err != nil {
		return nil, err
	}
	if src.ID == tgt.ID {
		return nil, ErrAssetMergeSameRef
	}
	if src.MergedInto != nil {
		return nil, ErrAssetMergeSourceMerged
	}
	if src.OwnerScope != tgt.OwnerScope {
		return nil, ErrAssetMergeScopeMismatch
	}
	if src.ArchivedAt != nil || tgt.ArchivedAt != nil {
		return nil, ErrAssetMergeArchived
	}
	// Resolve the target chain to its final root.
	root := tgt
	seen := map[int64]bool{src.ID: true, tgt.ID: true}
	rawTarget := tgt.ID
	for steps := 0; ; steps++ {
		if steps > 32 {
			return nil, ErrAssetMergeCycle
		}
		if root.MergedInto == nil {
			break
		}
		next := *root.MergedInto
		if seen[next] || next == src.ID {
			return nil, ErrAssetMergeCycle
		}
		seen[next] = true
		nextRow, err := run.loadRefForUpdate(next)
		if errors.Is(err, ErrAssetPlaneNotFound) {
			return nil, ErrAssetMergeCycle
		}
		if err != nil {
			return nil, err
		}
		if nextRow.Plane != plane || nextRow.OwnerScope != tgt.OwnerScope {
			return nil, ErrAssetMergeCycle
		}
		if nextRow.ArchivedAt != nil {
			return nil, ErrAssetMergeArchived
		}
		root = nextRow
	}
	if root.Kind != src.Kind {
		return nil, ErrAssetMergeKindMismatch
	}
	run.ownerScopeID = src.OwnerScope
	if err := run.mergeRef(src.ID, root.ID, false); err != nil {
		return nil, err
	}
	report := &AssetMergeReport{
		Plane:                plane,
		Source:               AssetMergeRefSummary{RefID: src.ID, Kind: src.Kind, Name: src.Name},
		Target:               AssetMergeRefSummary{RefID: root.ID, Kind: root.Kind, Name: root.Name},
		RequestedTargetRefID: root.ID,
		RawTargetRefID:       rawTarget,
		ChainResolved:        root.ID != rawTarget,
		MergedRefs:           append([]int64(nil), run.mergedRefs...),
	}
	tables := make([]string, 0, len(run.report))
	for name := range run.report {
		tables = append(tables, name)
	}
	sort.Strings(tables)
	active := make([]string, 0, len(tables))
	for _, name := range tables {
		r := run.report[name]
		if r.Rebound == 0 && r.Merged == 0 && r.Superseded == 0 && r.Deleted == 0 && r.Preserved == 0 && len(r.Conflicts) == 0 {
			continue
		}
		active = append(active, name)
		report.Tables = append(report.Tables, *r)
		report.Totals.Rebound += r.Rebound
		report.Totals.Merged += r.Merged
		report.Totals.Superseded += r.Superseded
		report.Totals.Deleted += r.Deleted
		report.Totals.Preserved += r.Preserved
	}
	return report, nil
}

// ---------------------------------------------------------------------------
// Merge recursion
// ---------------------------------------------------------------------------

func (m *assetMergeRun) mergeRef(srcID, tgtID int64, cascade bool) error {
	if srcID == tgtID {
		return ErrAssetMergeSameRef
	}
	key := [2]int64{srcID, tgtID}
	if m.visited[key] {
		return nil
	}
	m.visited[key] = true
	// Re-verify both endpoints inside the transaction: cascaded merges are
	// discovered from child rows and must obey the same invariants.
	var srcPlane, srcKind string
	var srcOwner int64
	var srcMerged sql.NullInt64
	var srcArchived sql.NullTime
	if err := m.tx.QueryRow(`SELECT plane, kind, owner_scope_id, merged_into_ref_id, archived_at FROM asset_refs WHERE id=$1 FOR UPDATE`, srcID).
		Scan(&srcPlane, &srcKind, &srcOwner, &srcMerged, &srcArchived); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAssetPlaneNotFound
		}
		return err
	}
	if srcMerged.Valid {
		return ErrAssetMergeSourceMerged
	}
	var tgtPlane, tgtKind string
	var tgtOwner int64
	var tgtArchived sql.NullTime
	if err := m.tx.QueryRow(`SELECT plane, kind, owner_scope_id, archived_at FROM asset_refs WHERE id=$1 FOR UPDATE`, tgtID).
		Scan(&tgtPlane, &tgtKind, &tgtOwner, &tgtArchived); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAssetMergeCycle
		}
		return err
	}
	if srcPlane != m.plane || tgtPlane != m.plane || srcOwner != tgtOwner || srcKind != tgtKind {
		if cascade {
			return fmt.Errorf("%w: cascaded ref %d -> %d is not mergeable", ErrAssetMergeKindMismatch, srcID, tgtID)
		}
		return ErrAssetMergeKindMismatch
	}
	if srcArchived.Valid || tgtArchived.Valid {
		if cascade {
			return fmt.Errorf("%w: cascaded ref %d -> %d is archived", ErrAssetMergeArchived, srcID, tgtID)
		}
		return ErrAssetMergeArchived
	}
	objectTable := assetMergeObjectTable(m.plane, srcKind)
	// 1. Tables whose columns reference asset_refs directly.
	for _, edge := range m.direct {
		if edge.Column == "ref_id" {
			continue
		}
		if err := m.rebindColumn(edge, srcID, tgtID); err != nil {
			return err
		}
	}
	if res, err := m.tx.Exec(`UPDATE risk_intel_match_events SET asset_ref_id=$1 WHERE asset_ref_id=$2`, tgtID, srcID); err != nil {
		return err
	} else if n, _ := res.RowsAffected(); n > 0 {
		m.rep("risk_intel_match_events").Rebound += int(n)
	}
	// 2. Children that reference this kind's object table by ref_id.
	if objectTable != "" {
		for _, edge := range m.childByTable[objectTable] {
			if err := m.rebindColumn(edge, srcID, tgtID); err != nil {
				return err
			}
		}
		if err := m.mergeObjectRows(objectTable, srcKind, srcID, tgtID); err != nil {
			return err
		}
	}
	// 3. Aggregate visibility window on the target and mark the source.
	if _, err := m.tx.Exec(`
UPDATE asset_refs
SET first_seen = LEAST(first_seen, (SELECT first_seen FROM asset_refs WHERE id=$1)),
    last_seen = GREATEST(last_seen, (SELECT last_seen FROM asset_refs WHERE id=$1)),
    updated_at = now()
WHERE id=$2`, srcID, tgtID); err != nil {
		return err
	}
	if _, err := m.tx.Exec(`
UPDATE asset_refs SET merged_into_ref_id=$2, merged_at=$3, merged_by=$4, updated_at=now() WHERE id=$1`,
		srcID, tgtID, m.now, m.actor); err != nil {
		return err
	}
	m.rep("asset_refs").Merged++
	m.mergedRefs = append(m.mergedRefs, srcID)
	return nil
}

// ---------------------------------------------------------------------------
// Column rebinding
// ---------------------------------------------------------------------------

func (m *assetMergeRun) rebindColumn(edge assetMergeEdge, src, tgt int64) error {
	spec, ok := assetMergeRegistry[edge.Table]
	if !ok {
		return fmt.Errorf("%w: %s", ErrAssetMergeUnsupportedTable, edge.Table)
	}
	switch spec.Strategy {
	case mergeStrategyAudit, mergeStrategySideEffect:
		return nil
	case mergeStrategyObservations:
		return m.once(edge.Table, func() error { return m.mergeObservations(src, tgt) })
	case mergeStrategyRelations:
		return m.once(edge.Table, func() error { return m.mergeRelations(src, tgt) })
	case mergeStrategyIdentifiers:
		return m.once(edge.Table, func() error { return m.mergeIdentifiers(src, tgt) })
	case mergeStrategyFieldClaims:
		return m.once(edge.Table, func() error { return m.mergeFieldClaims(edge.Table, src, tgt) })
	case mergeStrategyEntryScores:
		return m.once(edge.Table, func() error { return m.mergeEntryScores(src, tgt) })
	case mergeStrategyCandidates:
		return m.once(edge.Table, func() error { return m.mergeCandidates(src, tgt) })
	default:
		return m.rebindGenericColumn(spec, edge, src, tgt)
	}
}

func (m *assetMergeRun) once(table string, fn func() error) error {
	if m.processed[table] {
		return nil
	}
	m.processed[table] = true
	return fn()
}

func (m *assetMergeRun) rebindGenericColumn(spec assetMergeTableSpec, edge assetMergeEdge, src, tgt int64) error {
	rep := m.rep(edge.Table)
	table := assetMergeIdent(edge.Table)
	column := assetMergeIdent(edge.Column)
	rule := spec.Conflict[edge.Column]
	keyCond := func(left, right string) string {
		parts := make([]string, 0, len(rule.Keys))
		for _, k := range rule.Keys {
			id := assetMergeIdent(k)
			parts = append(parts, left+"."+id+" = "+right+"."+id)
		}
		return strings.Join(parts, " AND ")
	}
	switch rule.Kind {
	case mergeConflictCascadeRef:
		sel := `SELECT ref_id, ` + columnsList(rule.Keys) + ` FROM ` + table + ` WHERE ` + column + ` = $1 ORDER BY ref_id FOR UPDATE`
		rows, err := m.tx.Query(sel, src)
		if err != nil {
			return err
		}
		type cascadeRow struct {
			refID int64
			keys  []string
		}
		var pending []cascadeRow
		for rows.Next() {
			var refID int64
			keys := make([]string, len(rule.Keys))
			dest := []any{&refID}
			for i := range keys {
				dest = append(dest, &keys[i])
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return err
			}
			pending = append(pending, cascadeRow{refID: refID, keys: keys})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, row := range pending {
			args := []any{tgt}
			conds := []string{column + " = $1"}
			for i, k := range rule.Keys {
				args = append(args, row.keys[i])
				conds = append(conds, assetMergeIdent(k)+" = $"+strconv.Itoa(len(args)))
			}
			args = append(args, row.refID)
			var twin int64
			err := m.tx.QueryRow(`SELECT ref_id FROM `+table+` WHERE `+strings.Join(conds, " AND ")+
				` AND ref_id <> $`+strconv.Itoa(len(args))+` LIMIT 1`, args...).Scan(&twin)
			if errors.Is(err, sql.ErrNoRows) {
				res, err := m.tx.Exec(`UPDATE `+table+` SET `+column+` = $1 WHERE ref_id = $2`, tgt, row.refID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					rep.Rebound += int(n)
				}
				continue
			}
			if err != nil {
				return err
			}
			if err := m.mergeRef(row.refID, twin, true); err != nil {
				return err
			}
		}
		return nil
	case mergeConflictDropSourceRow:
		if len(rule.Keys) == 0 {
			// Unique on the rewritten column alone: any existing target row wins.
			if _, err := m.tx.Exec(`DELETE FROM `+table+` s WHERE s.`+column+` = $1 AND EXISTS (SELECT 1 FROM `+table+` e WHERE e.`+column+` = $2)`, src, tgt); err != nil {
				return err
			}
		} else {
			del := `DELETE FROM ` + table + ` s WHERE s.` + column + ` = $1 AND EXISTS (SELECT 1 FROM ` + table + ` e WHERE e.` + column + ` = $2 AND ` + keyCond("e", "s") + `)`
			res, err := m.tx.Exec(del, src, tgt)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rep.Merged += int(n)
			}
		}
		res, err := m.tx.Exec(`UPDATE `+table+` SET `+column+` = $1 WHERE `+column+` = $2`, tgt, src)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Rebound += int(n)
		}
		return nil
	case mergeConflictMergeTimestamps:
		upd := `UPDATE ` + table + ` e SET
	first_seen = LEAST(e.first_seen, s.first_seen),
	last_seen = GREATEST(e.last_seen, s.last_seen),
	confidence = GREATEST(e.confidence, s.confidence),
	updated_at = now()
FROM ` + table + ` s
WHERE s.` + column + ` = $1 AND e.` + column + ` = $2 AND e.id <> s.id AND ` + keyCond("e", "s")
		if _, err := m.tx.Exec(upd, src, tgt); err != nil {
			return err
		}
		del := `DELETE FROM ` + table + ` s WHERE s.` + column + ` = $1 AND EXISTS (SELECT 1 FROM ` + table + ` e WHERE e.` + column + ` = $2 AND e.id <> s.id AND ` + keyCond("e", "s") + `)`
		res, err := m.tx.Exec(del, src, tgt)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Merged += int(n)
		}
		res, err = m.tx.Exec(`UPDATE `+table+` SET `+column+` = $1 WHERE `+column+` = $2`, tgt, src)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Rebound += int(n)
		}
		return nil
	default:
		res, err := m.tx.Exec(`UPDATE `+table+` SET `+column+` = $1 WHERE `+column+` = $2`, tgt, src)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Rebound += int(n)
		}
		return nil
	}
}

func columnsList(cols []string) string {
	if len(cols) == 0 {
		return "1"
	}
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = assetMergeIdent(c)
	}
	return strings.Join(out, ", ")
}

// ---------------------------------------------------------------------------
// Specialized reference tables
// ---------------------------------------------------------------------------

func (m *assetMergeRun) mergeObservations(src, tgt int64) error {
	rep := m.rep("asset_observations")
	if _, err := m.tx.Exec(`
UPDATE asset_observations e SET
	first_seen = LEAST(e.first_seen, s.first_seen),
	last_seen = GREATEST(e.last_seen, s.last_seen),
	confidence = GREATEST(e.confidence, s.confidence),
	evidence = s.evidence || e.evidence,
	created_at = LEAST(e.created_at, s.created_at)
FROM asset_observations s
WHERE s.asset_ref_id = $1 AND e.asset_ref_id = $2
  AND e.source_kind = s.source_kind AND e.source_id = s.source_id AND e.method = s.method`,
		src, tgt); err != nil {
		return err
	}
	del := `
DELETE FROM asset_observations s
WHERE s.asset_ref_id = $1 AND EXISTS (
	SELECT 1 FROM asset_observations e
	WHERE e.asset_ref_id = $2 AND e.source_kind = s.source_kind
	  AND e.source_id = s.source_id AND e.method = s.method)`
	res, err := m.tx.Exec(del, src, tgt)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		rep.Merged += int(n)
	}
	res, err = m.tx.Exec(`UPDATE asset_observations SET asset_ref_id = $1 WHERE asset_ref_id = $2`, tgt, src)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		rep.Rebound += int(n)
	}
	return nil
}

func (m *assetMergeRun) mergeRelations(src, tgt int64) error {
	rep := m.rep("asset_relations")
	type relRow struct {
		id           int64
		from, to     int64
		kind         string
		sourceKind   string
		sourceID     string
		evidence     string
		confidence   float64
		firstSeen    time.Time
		lastSeen     time.Time
		confirmed    sql.NullTime
		reviewState  string
		reviewedBy   string
		reviewedAt   sql.NullTime
		reviewReason string
	}
	rows, err := m.tx.Query(`
SELECT id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id,
       COALESCE(evidence, '{}'::jsonb)::text, confidence, first_seen, last_seen, confirmed_at,
       review_state, reviewed_by, reviewed_at, review_reason
FROM asset_relations
WHERE from_ref_id = $1 OR to_ref_id = $1
ORDER BY id
FOR UPDATE`, src)
	if err != nil {
		return err
	}
	var list []relRow
	for rows.Next() {
		var r relRow
		if err := rows.Scan(&r.id, &r.from, &r.to, &r.kind, &r.sourceKind, &r.sourceID, &r.evidence, &r.confidence, &r.firstSeen, &r.lastSeen, &r.confirmed,
			&r.reviewState, &r.reviewedBy, &r.reviewedAt, &r.reviewReason); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, r := range list {
		nf, nt := r.from, r.to
		if nf == src {
			nf = tgt
		}
		if nt == src {
			nt = tgt
		}
		if nf == nt {
			if _, err := m.tx.Exec(`DELETE FROM asset_relations WHERE id = $1`, r.id); err != nil {
				return err
			}
			rep.Deleted++
			continue
		}
		var existingID int64
		err := m.tx.QueryRow(`
SELECT id FROM asset_relations
WHERE from_ref_id = $1 AND to_ref_id = $2 AND relation_kind = $3
  AND source_kind = $4 AND source_id = $5 AND id <> $6
ORDER BY id LIMIT 1`, nf, nt, r.kind, r.sourceKind, r.sourceID, r.id).Scan(&existingID)
		if err == nil {
			var existing assetRelationReviewVerdict
			if err := m.tx.QueryRow(`SELECT review_state, reviewed_by, reviewed_at, review_reason FROM asset_relations WHERE id = $1`, existingID).
				Scan(&existing.state, &existing.by, &existing.at, &existing.reason); err != nil {
				return err
			}
			mergedReview := mergeAssetRelationReview(existing, assetRelationReviewVerdict{
				state: r.reviewState, by: r.reviewedBy, at: r.reviewedAt, reason: r.reviewReason,
			})
			if _, err := m.tx.Exec(`
UPDATE asset_relations SET
	evidence = $2::jsonb || evidence,
	confidence = GREATEST(confidence, $3),
	first_seen = LEAST(first_seen, $4),
	last_seen = GREATEST(last_seen, $5),
	confirmed_at = LEAST(confirmed_at, $6),
	review_state = $7,
	reviewed_by = $8,
	reviewed_at = $9,
	review_reason = $10,
	updated_at = now()
WHERE id = $1`, existingID, r.evidence, r.confidence, r.firstSeen, r.lastSeen, r.confirmed,
				mergedReview.state, mergedReview.by, mergedReview.at, mergedReview.reason); err != nil {
				return err
			}
			if _, err := m.tx.Exec(`DELETE FROM asset_relations WHERE id = $1`, r.id); err != nil {
				return err
			}
			rep.Merged++
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE asset_relations SET from_ref_id = $1, to_ref_id = $2, updated_at = now() WHERE id = $3`, nf, nt, r.id); err != nil {
			return err
		}
		rep.Rebound++
	}
	return nil
}

type assetRelationReviewVerdict struct {
	state  string
	by     string
	at     sql.NullTime
	reason string
}

func assetRelationReviewRank(state string) int {
	switch state {
	case "rejected":
		return 3
	case "confirmed":
		return 2
	default:
		return 1
	}
}

// mergeAssetRelationReview applies the merge contract for relation review
// verdicts: rejected > confirmed > unreviewed. When both sides carry the same
// verdict the newer reviewed_at wins and reviewed_by / review_reason travel
// with the winning verdict.
func mergeAssetRelationReview(a, b assetRelationReviewVerdict) assetRelationReviewVerdict {
	rankA, rankB := assetRelationReviewRank(a.state), assetRelationReviewRank(b.state)
	switch {
	case rankA > rankB:
		return a
	case rankB > rankA:
		return b
	case rankA == 1:
		return assetRelationReviewVerdict{state: "unreviewed"}
	default:
		if b.at.Valid && (!a.at.Valid || b.at.Time.After(a.at.Time)) {
			return b
		}
		return a
	}
}

func (m *assetMergeRun) mergeIdentifiers(src, tgt int64) error {
	rep := m.rep("asset_identifiers")
	type identRow struct {
		id                                  int64
		strength, status                    string
		kind, namespace, scopeKey, valueKey string
	}
	rows, err := m.tx.Query(`
SELECT id, strength, status, kind, namespace, scope_key, value_key
FROM asset_identifiers WHERE asset_ref_id = $1 ORDER BY id FOR UPDATE`, src)
	if err != nil {
		return err
	}
	var list []identRow
	for rows.Next() {
		var r identRow
		if err := rows.Scan(&r.id, &r.strength, &r.status, &r.kind, &r.namespace, &r.scopeKey, &r.valueKey); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, r := range list {
		conflict := false
		if r.strength == "stable" && r.status == "active" {
			var one int
			err := m.tx.QueryRow(`
SELECT 1 FROM asset_identifiers
WHERE asset_ref_id = $1 AND owner_scope_id = $2 AND plane = $3 AND kind = $4
  AND namespace = $5 AND scope_key = $6 AND value_key = $7
  AND strength = 'stable' AND status = 'active'
LIMIT 1`, tgt, m.ownerScopeID, m.plane, r.kind, r.namespace, r.scopeKey, r.valueKey).Scan(&one)
			if err == nil {
				conflict = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if conflict {
			if _, err := m.tx.Exec(`UPDATE asset_identifiers SET status = 'superseded', updated_at = now() WHERE id = $1`, r.id); err != nil {
				return err
			}
			rep.Superseded++
			continue
		}
		if _, err := m.tx.Exec(`UPDATE asset_identifiers SET asset_ref_id = $1, updated_at = now() WHERE id = $2`, tgt, r.id); err != nil {
			return err
		}
		rep.Rebound++
	}
	return nil
}

func (m *assetMergeRun) mergeFieldClaims(table string, src, tgt int64) error {
	rep := m.rep(table)
	type claimKey struct {
		fieldKey, sourceKind, sourceID string
	}
	rows, err := m.tx.Query(`SELECT field_key, source_kind, source_id FROM asset_field_claims WHERE asset_ref_id = $1 ORDER BY field_key, source_kind, source_id`, src)
	if err != nil {
		return err
	}
	var keys []claimKey
	for rows.Next() {
		var k claimKey
		if err := rows.Scan(&k.fieldKey, &k.sourceKind, &k.sourceID); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, k := range keys {
		existing, err := loadFieldClaimsTx(m.tx, tgt, k.fieldKey)
		if err != nil {
			return err
		}
		var match *fieldClaimRow
		for i := range existing {
			if existing[i].SourceKind == k.sourceKind && existing[i].SourceID == k.sourceID {
				match = &existing[i]
				break
			}
		}
		if match == nil {
			if _, err := m.tx.Exec(`UPDATE asset_field_claims SET asset_ref_id = $1, updated_at = now()
WHERE asset_ref_id = $2 AND field_key = $3 AND source_kind = $4 AND source_id = $5`,
				tgt, src, k.fieldKey, k.sourceKind, k.sourceID); err != nil {
				return err
			}
			rep.Rebound++
			continue
		}
		var incoming fieldClaimRow
		var raw []byte
		if err := m.tx.QueryRow(`SELECT value, field_policy, priority, confidence, method, observed_at
FROM asset_field_claims WHERE asset_ref_id = $1 AND field_key = $2 AND source_kind = $3 AND source_id = $4`,
			src, k.fieldKey, k.sourceKind, k.sourceID).Scan(&raw, &incoming.Policy, &incoming.Priority, &incoming.Confidence, &incoming.Method, &incoming.ObservedAt); err != nil {
			return err
		}
		_ = json.Unmarshal(raw, &incoming.Value)
		incoming.SourceKind = k.sourceKind
		incoming.SourceID = k.sourceID
		if fieldClaimOutranks(incoming, *match) {
			if _, err := m.tx.Exec(`DELETE FROM asset_field_claims WHERE asset_ref_id = $1 AND field_key = $2 AND source_kind = $3 AND source_id = $4`,
				tgt, k.fieldKey, k.sourceKind, k.sourceID); err != nil {
				return err
			}
			if _, err := m.tx.Exec(`UPDATE asset_field_claims SET asset_ref_id = $1, updated_at = now()
WHERE asset_ref_id = $2 AND field_key = $3 AND source_kind = $4 AND source_id = $5`,
				tgt, src, k.fieldKey, k.sourceKind, k.sourceID); err != nil {
				return err
			}
		} else {
			if _, err := m.tx.Exec(`DELETE FROM asset_field_claims WHERE asset_ref_id = $1 AND field_key = $2 AND source_kind = $3 AND source_id = $4`,
				src, k.fieldKey, k.sourceKind, k.sourceID); err != nil {
				return err
			}
		}
		rep.Merged++
	}
	kind, _, _, err := m.refKind(tgt)
	if err != nil {
		return err
	}
	if tableName := assetMergeObjectTable(m.plane, kind); tableName != "" {
		if err := m.reprojectTargetClaims(tableName, tgt); err != nil {
			return err
		}
	}
	return nil
}

func (m *assetMergeRun) refKind(refID int64) (kind string, owner int64, plane string, err error) {
	err = m.tx.QueryRow(`SELECT kind, owner_scope_id, plane FROM asset_refs WHERE id = $1`, refID).Scan(&kind, &owner, &plane)
	return
}

type assetMergeScoreRow struct {
	scoreID             int64
	entryKind, entryKey string
	priority            sql.NullFloat64
	scoredAt            time.Time
}

func (m *assetMergeRun) mergeEntryScores(src, tgt int64) error {
	rep := m.rep("asset_entry_scores")
	rows, err := m.tx.Query(`SELECT score_id, entry_kind, entry_key, priority_score, scored_at FROM asset_entry_scores WHERE asset_ref_id = $1 ORDER BY score_id FOR UPDATE`, src)
	if err != nil {
		return err
	}
	var list []assetMergeScoreRow
	for rows.Next() {
		var r assetMergeScoreRow
		if err := rows.Scan(&r.scoreID, &r.entryKind, &r.entryKey, &r.priority, &r.scoredAt); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, r := range list {
		var existing assetMergeScoreRow
		err := m.tx.QueryRow(`SELECT score_id, entry_kind, entry_key, priority_score, scored_at FROM asset_entry_scores
WHERE asset_ref_id = $1 AND entry_kind = $2 AND entry_key = $3 FOR UPDATE`, tgt, r.entryKind, r.entryKey).
			Scan(&existing.scoreID, &existing.entryKind, &existing.entryKey, &existing.priority, &existing.scoredAt)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := m.tx.Exec(`UPDATE asset_entry_scores SET asset_ref_id = $1 WHERE score_id = $2`, tgt, r.scoreID); err != nil {
				return err
			}
			if _, err := m.tx.Exec(`UPDATE asset_entry_priority_feedback SET asset_ref_id = $1 WHERE score_id = $2`, tgt, r.scoreID); err != nil {
				return err
			}
			rep.Rebound++
			continue
		}
		if err != nil {
			return err
		}
		srcBetter := scoreRowOutranks(r, existing)
		winner, loser := existing.scoreID, r.scoreID
		if srcBetter {
			winner, loser = r.scoreID, existing.scoreID
		}
		// Preserve an operator business-impact annotation on the surviving row.
		if _, err := m.tx.Exec(`
INSERT INTO asset_entry_business_impact(score_id, rating, rationale, actor_user_id, actor_name, updated_at)
SELECT $1, rating, rationale, actor_user_id, actor_name, updated_at
FROM asset_entry_business_impact WHERE score_id = $2
ON CONFLICT (score_id) DO NOTHING`, winner, loser); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`DELETE FROM asset_entry_business_impact WHERE score_id = $1`, loser); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE asset_entry_priority_feedback SET score_id = $1, asset_ref_id = $2 WHERE score_id = $3`, winner, tgt, loser); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE asset_entry_priority_feedback SET asset_ref_id = $1 WHERE score_id = $2`, tgt, winner); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`DELETE FROM asset_entry_scores WHERE score_id = $1`, loser); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE asset_entry_scores SET asset_ref_id = $1 WHERE score_id = $2`, tgt, winner); err != nil {
			return err
		}
		rep.Merged++
	}
	if rep.Rebound+rep.Merged > 0 {
		// Shadow scores hang off the live score row. Moving or keeping a score on
		// the target carries its shadow rows along; a losing score row deletes
		// its shadows by foreign-key cascade.
		if _, err := m.tx.Exec(`
UPDATE asset_entry_shadow_scores ss SET asset_ref_id = es.asset_ref_id
FROM asset_entry_scores es
WHERE ss.score_id = es.score_id AND ss.asset_ref_id <> es.asset_ref_id`); err != nil {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE asset_entry_scores SET score_status = 'recompute_pending' WHERE asset_ref_id = $1 AND score_status = 'current'`, tgt); err != nil {
			return err
		}
	}
	return nil
}

func scoreRowOutranks(a, b assetMergeScoreRow) bool {
	if a.priority.Valid != b.priority.Valid {
		return a.priority.Valid
	}
	if a.priority.Valid && a.priority.Float64 != b.priority.Float64 {
		return a.priority.Float64 > b.priority.Float64
	}
	if !a.scoredAt.Equal(b.scoredAt) {
		return a.scoredAt.After(b.scoredAt)
	}
	return a.scoreID < b.scoreID
}

func (m *assetMergeRun) mergeCandidates(src, tgt int64) error {
	rep := m.rep("asset_candidates")
	res, err := m.tx.Exec(`UPDATE asset_candidates SET resolved_ref_id = $1, updated_at = now() WHERE resolved_ref_id = $2`, tgt, src)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		rep.Rebound += int(n)
	}
	res, err = m.tx.Exec(`
UPDATE asset_candidates SET state = 'superseded', resolved_ref_id = $4,
	resolution_reason = 'ref_merged', resolved_by = $5, resolved_at = $6, updated_at = now()
WHERE owner_scope_id = $1 AND plane = $2 AND state = 'pending'
  AND candidate_key LIKE 'candidate:duplicate_suspect:%'
  AND (payload->>'ref_a' = $3 OR payload->>'ref_b' = $3)`,
		m.ownerScopeID, m.plane, strconv.FormatInt(src, 10), tgt, m.actor, m.now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		rep.Superseded += int(n)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Object row merge
// ---------------------------------------------------------------------------

func (m *assetMergeRun) tableColumns(table string) ([]assetMergeColumn, error) {
	if cols, ok := m.cols[table]; ok {
		return cols, nil
	}
	rows, err := m.tx.Query(`
SELECT column_name, udt_name FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = $1
ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []assetMergeColumn
	for rows.Next() {
		var c assetMergeColumn
		if err := rows.Scan(&c.Name, &c.Udt); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrAssetMergeUnsupportedTable, table)
	}
	m.cols[table] = cols
	return cols, nil
}

func (m *assetMergeRun) loadObjectRow(table string, refID int64) (map[string]any, error) {
	var raw []byte
	err := m.tx.QueryRow(`SELECT to_jsonb(t) FROM `+assetMergeIdent(table)+` t WHERE t.ref_id = $1 FOR UPDATE`, refID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (m *assetMergeRun) ensureObjectMoveSafe(table string, row map[string]any, targetRefID int64) error {
	keys, ok := assetMergeObjectUniqueKeys[table]
	if !ok {
		return nil
	}
	args := []any{}
	conds := []string{}
	for _, k := range keys {
		v := row[k]
		if v == nil {
			conds = append(conds, assetMergeIdent(k)+" IS NULL")
			continue
		}
		args = append(args, v)
		conds = append(conds, assetMergeIdent(k)+" = $"+strconv.Itoa(len(args)))
	}
	if len(conds) == 0 {
		return nil
	}
	args = append(args, targetRefID)
	var existing int64
	err := m.tx.QueryRow(`SELECT ref_id FROM `+assetMergeIdent(table)+` WHERE `+strings.Join(conds, " AND ")+
		` AND ref_id <> $`+strconv.Itoa(len(args))+` LIMIT 1`, args...).Scan(&existing)
	if err == nil {
		return fmt.Errorf("%w: %s already uses this object key", ErrAssetMergeObjectConflict, table)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (m *assetMergeRun) mergeObjectRows(table, kind string, src, tgt int64) error {
	rep := m.rep(table)
	cols, err := m.tableColumns(table)
	if err != nil {
		return err
	}
	srcRow, err := m.loadObjectRow(table, src)
	if err != nil {
		return err
	}
	if srcRow == nil {
		return nil
	}
	tgtRow, err := m.loadObjectRow(table, tgt)
	if err != nil {
		return err
	}
	if tgtRow == nil {
		if err := m.ensureObjectMoveSafe(table, srcRow, tgt); err != nil {
			return err
		}
		res, err := m.tx.Exec(`UPDATE `+assetMergeIdent(table)+` SET ref_id = $1 WHERE ref_id = $2`, tgt, src)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Rebound += int(n)
		}
		return nil
	}
	// Validate explicit field choices against real scalar columns.
	for field, choice := range m.choices {
		if choice != "source" && choice != "target" {
			return fmt.Errorf("%w: %s", ErrAssetMergeInvalidChoice, field)
		}
		col, ok := findColumn(cols, field)
		if !ok || col.Udt == "_text" || col.Udt == "jsonb" || field == "ref_id" || field == "owner_scope_id" || field == "created_at" {
			return fmt.Errorf("%w: %s", ErrAssetMergeInvalidChoice, field)
		}
	}
	changes := map[string]any{}
	final := map[string]any{}
	for k, v := range tgtRow {
		final[k] = v
	}
	for _, col := range cols {
		switch col.Name {
		case "ref_id", "owner_scope_id", "created_at":
			continue
		}
		sv := srcRow[col.Name]
		tv := tgtRow[col.Name]
		choice := m.choices[col.Name]
		merged, conflict := mergeObjectValue(table, col.Name, col.Udt, sv, tv, choice)
		if conflict != nil {
			rep.Conflicts = append(rep.Conflicts, *conflict)
		}
		if merged == nil && tv == nil {
			continue
		}
		if canonicalClaimValue(merged) != canonicalClaimValue(tv) {
			changes[col.Name] = merged
			final[col.Name] = merged
		}
	}
	if table == "intranet_hosts" {
		missing := hostMissingFields(
			asStringValue(final["hostname"]), asStringValue(final["fqdn"]), asStringValue(final["operating_system"]),
			asStringSliceValue(final["ip_addresses"]), asStringSliceValue(final["mac_addresses"]))
		if canonicalClaimValue([]any{toStringSliceAny(missing)}) != canonicalClaimValue([]any{toStringSliceAny(tgtRow["missing_fields"])}) {
			changes["missing_fields"] = missing
		}
	}
	if len(changes) > 0 {
		args := []any{tgt}
		sets := []string{}
		changedUpdatedAt := false
		for _, col := range cols {
			v, ok := changes[col.Name]
			if !ok {
				continue
			}
			param, cast, err := assetMergeSQLValue(col.Udt, v)
			if err != nil {
				return fmt.Errorf("%w: %s.%s: %v", ErrAssetMergeUnsupportedTable, table, col.Name, err)
			}
			args = append(args, param)
			sets = append(sets, assetMergeIdent(col.Name)+" = $"+strconv.Itoa(len(args))+cast)
			if col.Name == "updated_at" {
				changedUpdatedAt = true
			}
		}
		if !changedUpdatedAt {
			if _, ok := findColumn(cols, "updated_at"); ok {
				sets = append(sets, `"updated_at" = now()`)
			}
		}
		if len(sets) > 0 {
			query := `UPDATE ` + assetMergeIdent(table) + ` SET ` + strings.Join(sets, ", ") + ` WHERE ref_id = $1`
			if _, err := m.tx.Exec(query, args...); err != nil {
				return err
			}
		}
	}
	if _, err := m.tx.Exec(`DELETE FROM `+assetMergeIdent(table)+` WHERE ref_id = $1`, src); err != nil {
		return err
	}
	rep.Merged++
	return nil
}

func findColumn(cols []assetMergeColumn, name string) (assetMergeColumn, bool) {
	for _, c := range cols {
		if c.Name == name {
			return c, true
		}
	}
	return assetMergeColumn{}, false
}

func isEmptyMergeValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func asTimeValue(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok || s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// mergeObjectValue folds a source object column into the target value.
// Target values win for conflicting scalars unless the operator chose the
// source for that column; sets are unioned, jsonb maps are merged with target
// precedence and timestamps keep the wider observation window.
func mergeObjectValue(table, col, udt string, sv, tv any, choice string) (any, *AssetMergeFieldConflict) {
	switch {
	case col == "first_seen":
		st, sok := asTimeValue(sv)
		tt, tok := asTimeValue(tv)
		if sok && tok {
			if st.Before(tt) {
				return sv, nil
			}
			return tv, nil
		}
	case col == "last_seen":
		st, sok := asTimeValue(sv)
		tt, tok := asTimeValue(tv)
		if sok && tok {
			if st.After(tt) {
				return sv, nil
			}
			return tv, nil
		}
	}
	if isEmptyMergeValue(tv) {
		if isEmptyMergeValue(sv) {
			return tv, nil
		}
		return sv, nil
	}
	if isEmptyMergeValue(sv) {
		return tv, nil
	}
	if canonicalClaimValue(sv) == canonicalClaimValue(tv) {
		return tv, nil
	}
	if col == "status" {
		if s, ok := tv.(string); ok && s == "deleted" {
			if sv != "deleted" {
				return sv, nil
			}
		}
		return tv, nil
	}
	switch udt {
	case "_text":
		if table == "intranet_hosts" && col == "missing_fields" {
			return tv, nil
		}
		out := append([]any{}, toAnySlice(tv)...)
		for _, item := range toAnySlice(sv) {
			found := false
			for _, existing := range out {
				if canonicalClaimValue(existing) == canonicalClaimValue(item) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, item)
			}
		}
		return out, nil
	case "jsonb":
		tm, tok := tv.(map[string]any)
		sm, sok := sv.(map[string]any)
		if tok && sok {
			out := map[string]any{}
			for k, v := range sm {
				out[k] = v
			}
			for k, v := range tm {
				out[k] = v
			}
			return out, nil
		}
	}
	suggested := "target"
	out := tv
	if choice == "source" {
		suggested = "source"
		out = sv
	}
	return out, &AssetMergeFieldConflict{
		Table: table, Field: col, SourceValue: sv, TargetValue: tv, Suggested: suggested,
	}
}

func toAnySlice(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return nil
}

func toStringSliceAny(v any) []string {
	out := []string{}
	for _, item := range toAnySlice(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// assetMergeSQLValue converts a JSON-decoded value into a driver parameter
// and the explicit SQL cast for the column's real type.
func assetMergeSQLValue(udt string, v any) (any, string, error) {
	switch udt {
	case "_text":
		return marshalStringArray(toStringSliceAny(v)), "::text[]", nil
	case "text", "varchar":
		if v == nil {
			return nil, "::text", nil
		}
		return asStringValue(v), "::text", nil
	case "bool":
		switch x := v.(type) {
		case bool:
			return x, "::boolean", nil
		case string:
			return strings.EqualFold(x, "true"), "::boolean", nil
		}
		return nil, "", fmt.Errorf("invalid boolean value")
	case "int2", "int4", "int8":
		return jsonInt64Value(v), "::bigint", nil
	case "float4", "float8":
		switch x := v.(type) {
		case float64:
			return x, "::double precision", nil
		}
		return nil, "", fmt.Errorf("invalid numeric value")
	case "jsonb":
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, "", err
		}
		return string(raw), "::jsonb", nil
	case "timestamptz", "timestamp":
		t, ok := asTimeValue(v)
		if !ok {
			return nil, "", fmt.Errorf("invalid timestamp value")
		}
		return t, "", nil
	}
	return nil, "", fmt.Errorf("unsupported column type %q", udt)
}

// ---------------------------------------------------------------------------
// Claim reprojection after a merge
// ---------------------------------------------------------------------------

func (m *assetMergeRun) reprojectTargetClaims(table string, targetRefID int64) error {
	rows, err := m.tx.Query(`SELECT DISTINCT field_key FROM asset_field_claims WHERE asset_ref_id = $1 ORDER BY field_key`, targetRefID)
	if err != nil {
		return err
	}
	var fields []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			rows.Close()
			return err
		}
		fields = append(fields, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(fields) == 0 {
		return nil
	}
	cols, err := m.tableColumns(table)
	if err != nil {
		return err
	}
	for _, fieldKey := range fields {
		claimRows, err := loadFieldClaimsTx(m.tx, targetRefID, fieldKey)
		if err != nil {
			return err
		}
		if len(claimRows) == 0 {
			continue
		}
		sortFieldClaimRows(claimRows)
		policy := provenancePolicy(claimRows)
		projected, _, ok := projectFieldClaims(policy, claimRows)
		if !ok || projected == nil {
			continue
		}
		if fieldKey == "extra" {
			raw, err := json.Marshal(projected)
			if err != nil {
				return err
			}
			if _, ok := findColumn(cols, "extra"); ok {
				if _, err := m.tx.Exec(`UPDATE `+assetMergeIdent(table)+` SET extra = COALESCE(extra, '{}'::jsonb) || $2::jsonb, updated_at = now() WHERE ref_id = $1`, targetRefID, string(raw)); err != nil {
					return err
				}
			}
			continue
		}
		colName := claimFieldColumn(fieldKey, cols)
		if colName == "" {
			continue
		}
		col, _ := findColumn(cols, colName)
		param, cast, err := assetMergeSQLValue(col.Udt, projected)
		if err != nil {
			return err
		}
		if _, err := m.tx.Exec(`UPDATE `+assetMergeIdent(table)+` SET `+assetMergeIdent(colName)+` = $2`+cast+`, updated_at = now() WHERE ref_id = $1`, targetRefID, param); err != nil {
			return err
		}
	}
	return nil
}

// claimFieldColumn maps a claim field key onto the object-table column that
// stores the projected value. Aliases mirror applyIntranetAcceptedToRow.
func claimFieldColumn(fieldKey string, cols []assetMergeColumn) string {
	candidates := []string{fieldKey}
	switch fieldKey {
	case "roles":
		candidates = []string{"critical_roles", "roles"}
	case "critical_roles":
		candidates = []string{"critical_roles"}
	case "technologies":
		candidates = []string{"tech_stack", "technologies"}
	}
	for _, name := range candidates {
		if _, ok := findColumn(cols, name); ok {
			return name
		}
	}
	return ""
}

// resolveMergedRefID follows merged_into_ref_id to the final root of a merge
// chain inside the same plane. Non-merged refs return refID unchanged.
func (s *AssetPlaneStore) resolveMergedRefID(plane string, refID int64) (int64, error) {
	if refID <= 0 {
		return refID, nil
	}
	root := refID
	for steps := 0; steps < 32; steps++ {
		var rowPlane string
		var next sql.NullInt64
		err := s.db.QueryRow(`SELECT plane, merged_into_ref_id FROM asset_refs WHERE id = $1`, root).Scan(&rowPlane, &next)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && rowPlane != plane) {
			return refID, nil
		}
		if err != nil {
			return refID, err
		}
		if !next.Valid {
			return root, nil
		}
		root = next.Int64
	}
	return refID, nil
}

// ResolveMergedRef exposes merged-ref resolution for read paths that query
// relations directly.
func (s *AssetPlaneStore) ResolveMergedRef(plane string, refID int64) (int64, error) {
	return s.resolveMergedRefID(plane, refID)
}
