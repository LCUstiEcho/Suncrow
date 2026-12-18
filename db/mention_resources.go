package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

type MentionSearchParams struct {
	ActorID       int64
	Query         string
	Kinds         []string
	Plane         string
	AssetKind     string
	Severity      string
	Status        string
	Limit         int
	ContextScopes []string
}

type effectiveMentionView struct {
	ResourceRefID int64
	EntityKind    string
	Lifecycle     string
	Freshness     string
	Label         string
	Description   string
	TypeLabelKey  string
	Facets        map[string]any
	OwnerScope    *MentionOwnerScope
	AgentPayload  map[string]any
	DisplayMeta   map[string]any
	Truncation    map[string]any
}

type resolvedMention struct {
	Selection      MentionSelection
	SourceRef      SourceRef
	CanonicalRef   SourceRef
	ResourceRefID  int64
	CanonicalRefID int64
	Resolution     string
	Preview        MentionPreview
	View           *effectiveMentionView
	Snapshot       MentionSnapshotRow
}

type MentionSnapshotRow struct {
	SchemaVersion   int
	EntityKind      string
	ResourceRefID   int64
	CanonicalRefID  int64
	Lifecycle       string
	Freshness       string
	DisplayLabel    string
	DisplayMetadata json.RawMessage
	AgentPayload    json.RawMessage
	PayloadSHA256   string
	SnapshotHash    string
	Truncation      json.RawMessage
}

func normalizeSearchKinds(kinds []string) ([]string, error) {
	if len(kinds) == 0 {
		return []string{EntityKindAsset, EntityKindFinding, EntityKindCompany}, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(kinds))
	for _, raw := range kinds {
		kind := strings.ToLower(strings.TrimSpace(raw))
		switch kind {
		case EntityKindAsset, EntityKindFinding, EntityKindCompany:
		default:
			return nil, mentionError("mention_unsupported_kind", "mention.error.unsupported_kind")
		}
		if !seen[kind] {
			seen[kind] = true
			out = append(out, kind)
		}
	}
	return out, nil
}

// SearchMentions performs a projection search in one read snapshot, then
// authoritatively reloads every candidate in that same snapshot before returning
// it. Search rows are never trusted as authorization or current object state.
func (d *DB) SearchMentions(ctx context.Context, params MentionSearchParams) (MentionSearchResult, error) {
	query := NormalizeMentionQuery(params.Query)
	if utf8.RuneCountInString(query) > MaxMentionQueryRunes {
		return MentionSearchResult{}, mentionError("invalid_content", "mention.error.query_too_long")
	}
	kinds, err := normalizeSearchKinds(params.Kinds)
	if err != nil {
		return MentionSearchResult{}, err
	}
	limit := params.Limit
	if limit <= 0 {
		limit = DefaultMentionLimit
	}
	if limit > MaxMentionLimit {
		limit = MaxMentionLimit
	}
	result := MentionSearchResult{
		SchemaVersion:      MentionSearchSchemaVersion,
		Limit:              limit,
		Items:              []MentionPreview{},
		AuthorizationScope: "actor_and_context",
	}
	tx, err := d.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	exactID := int64(0)
	exactKind := ""
	if id, err := strconv.ParseInt(query, 10, 64); err == nil && id > 0 && strconv.FormatInt(id, 10) == query {
		err := tx.QueryRowContext(ctx, `SELECT entity_kind FROM resource_refs WHERE id=$1`, id).Scan(&exactKind)
		if err == nil {
			exactID = id
		} else if !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
	}
	pattern := "%" + escapeLike(query) + "%"
	prefix := escapeLike(strings.ToLower(query)) + "%"
	scopes := nonEmptyStrings(params.ContextScopes)
	plane := strings.ToLower(strings.TrimSpace(params.Plane))
	assetKind := strings.ToLower(strings.TrimSpace(params.AssetKind))
	severity := strings.ToLower(strings.TrimSpace(params.Severity))
	status := strings.ToLower(strings.TrimSpace(params.Status))
	fetchLimit := limit*2 + 20
	if fetchLimit < 50 {
		fetchLimit = 50
	}
	if fetchLimit > 160 {
		fetchLimit = 160
	}
	rows, err := tx.QueryContext(ctx, `
SELECT d.resource_ref_id
FROM resource_search_documents d
WHERE d.lifecycle='active'
  AND d.entity_kind = ANY($1::text[])
  AND ($12::bigint > 0
       OR $2='' OR d.search_text ILIKE $3
       OR EXISTS (SELECT 1 FROM unnest(d.normalized_identifiers) ident WHERE ident ILIKE $3)
       OR d.resource_ref_id::text=$2)
  AND ($12::bigint = 0 OR d.resource_ref_id=$12::bigint)
  AND ($4='' OR COALESCE(d.facets->>'plane','')=$4)
  AND ($5='' OR COALESCE(d.facets->>'asset_kind','')=$5)
  AND ($6='' OR COALESCE(d.facets->>'severity','')=$6)
  AND ($7='' OR COALESCE(d.facets->>'status','')=$7 OR COALESCE(d.facets->>'lifecycle_status','')=$7)
ORDER BY
  (d.resource_ref_id::text=$2) DESC,
  (EXISTS (SELECT 1 FROM unnest(d.normalized_identifiers) ident WHERE ident=$8)) DESC,
  (cardinality($9::text[]) > 0 AND d.scope_keys && $9::text[]) DESC,
  (lower(d.label) LIKE $10) DESC,
  ts_rank_cd(d.search_tsv, plainto_tsquery('simple', $2)) DESC,
  similarity(d.search_text, lower($2)) DESC,
  d.resource_ref_id
LIMIT $11`, kinds, strings.ToLower(query), pattern, plane, assetKind, severity, status,
		strings.ToLower(query), scopes, prefix, fetchLimit, exactID)
	if err != nil {
		return result, err
	}
	allowedKinds := make(map[string]bool, len(kinds))
	for _, kind := range kinds {
		allowedKinds[kind] = true
	}
	ids := make([]int64, 0, fetchLimit)
	seen := map[int64]bool{}
	if exactID > 0 && allowedKinds[exactKind] {
		ids = append(ids, exactID)
		seen[exactID] = true
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()

	views, err := loadEffectiveMentionViewsTx(ctx, tx, ids)
	if err != nil {
		return result, err
	}
	matched := make([]MentionPreview, 0, limit+1)
	for _, id := range ids {
		view := views[id]
		if view == nil || view.Lifecycle != MentionLifecycleActive || !allowedKinds[view.EntityKind] ||
			!viewMatchesFilters(view, plane, assetKind, severity, status) {
			continue
		}
		matched = append(matched, buildMentionPreview(view))
		if len(matched) > limit {
			break
		}
	}
	if len(matched) > limit {
		result.HasMore = true
		matched = matched[:limit]
	}
	result.Items = matched
	return result, tx.Commit()
}

func viewMatchesFilters(view *effectiveMentionView, plane, assetKind, severity, status string) bool {
	if plane != "" && fmt.Sprint(view.Facets["plane"]) != plane {
		return false
	}
	if assetKind != "" && fmt.Sprint(view.Facets["asset_kind"]) != assetKind {
		return false
	}
	if severity != "" && fmt.Sprint(view.Facets["severity"]) != severity {
		return false
	}
	if status != "" {
		s1, s2 := fmt.Sprint(view.Facets["status"]), fmt.Sprint(view.Facets["lifecycle_status"])
		if s1 != status && s2 != status {
			return false
		}
	}
	return true
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func nonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func loadEffectiveMentionViewsTx(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64]*effectiveMentionView, error) {
	out := map[int64]*effectiveMentionView{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, `
SELECT r.id, r.entity_kind, s.lifecycle
FROM resource_refs r
JOIN resource_ref_state s ON s.resource_ref_id=r.id
WHERE r.id=ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	byKind := map[string][]int64{}
	for rows.Next() {
		v := &effectiveMentionView{
			Facets:       map[string]any{},
			DisplayMeta:  map[string]any{},
			Truncation:   map[string]any{},
			Freshness:    MentionFreshnessFresh,
			EntityKind:   "",
			Lifecycle:    "",
			AgentPayload: map[string]any{},
		}
		if err := rows.Scan(&v.ResourceRefID, &v.EntityKind, &v.Lifecycle); err != nil {
			rows.Close()
			return nil, err
		}
		out[v.ResourceRefID] = v
		byKind[v.EntityKind] = append(byKind[v.EntityKind], v.ResourceRefID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(byKind[EntityKindFinding]) > 0 {
		if err := loadFindingViewsTx(ctx, tx, byKind[EntityKindFinding], out); err != nil {
			return nil, err
		}
	}
	if len(byKind[EntityKindCompany]) > 0 {
		if err := loadCompanyViewsTx(ctx, tx, byKind[EntityKindCompany], out); err != nil {
			return nil, err
		}
	}
	if len(byKind[EntityKindAsset]) > 0 {
		if err := loadAssetViewsTx(ctx, tx, byKind[EntityKindAsset], out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type findingViewRow struct {
	refID, findingID int64
	name, vulnClass  string
	severity, status string
	summary          string
	assetIDsJSON     string
}

func loadFindingViewsTx(ctx context.Context, tx *sql.Tx, ids []int64, out map[int64]*effectiveMentionView) error {
	rows, err := tx.QueryContext(ctx, `
SELECT m.resource_ref_id, f.id, COALESCE(f.name,''), COALESCE(f.vulnclass,''),
       COALESCE(f.severity,''), COALESCE(f.status,''), COALESCE(f.summary,''), COALESCE(f.asset_ids::text,'[]')
FROM resource_ref_findings m
JOIN findings f ON f.id=m.finding_id
WHERE m.resource_ref_id=ANY($1::bigint[])`, ids)
	if err != nil {
		return err
	}
	items := make([]findingViewRow, 0, len(ids))
	assetIDs := map[int64]bool{}
	for rows.Next() {
		var r findingViewRow
		if err := rows.Scan(&r.refID, &r.findingID, &r.name, &r.vulnClass, &r.severity, &r.status, &r.summary, &r.assetIDsJSON); err != nil {
			rows.Close()
			return err
		}
		var ids []int64
		_ = json.Unmarshal([]byte(r.assetIDsJSON), &ids)
		for _, id := range ids {
			if id > 0 {
				assetIDs[id] = true
			}
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(assetIDs) == 0 {
		for _, r := range items {
			fillFindingView(out[r.refID], r, nil)
		}
		return nil
	}
	idsList := make([]int64, 0, len(assetIDs))
	for id := range assetIDs {
		idsList = append(idsList, id)
	}
	labels := map[int64]string{}
	arows, err := tx.QueryContext(ctx, `
SELECT id, COALESCE(NULLIF(app_name,''), NULLIF(page_title,''), NULLIF(domain,''), NULLIF(ip,''), NULLIF(url,''), 'Asset #'||id::text)
FROM assets WHERE id=ANY($1::bigint[])`, idsList)
	if err != nil {
		return err
	}
	for arows.Next() {
		var id int64
		var label string
		if err := arows.Scan(&id, &label); err != nil {
			arows.Close()
			return err
		}
		labels[id] = label
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return err
	}
	arows.Close()
	for _, r := range items {
		var aid []int64
		_ = json.Unmarshal([]byte(r.assetIDsJSON), &aid)
		names := make([]string, 0, len(aid))
		for _, id := range aid {
			if label := labels[id]; label != "" {
				names = append(names, label)
			}
		}
		fillFindingView(out[r.refID], r, names)
	}
	return nil
}

func fillFindingView(v *effectiveMentionView, r findingViewRow, affected []string) {
	if v == nil {
		return
	}
	label := strings.TrimSpace(r.name)
	if label == "" {
		label = strings.TrimSpace(r.vulnClass)
	}
	if label == "" {
		label = fmt.Sprintf("Finding #%d", r.findingID)
	}
	label, _ = TruncateGraphemes(label, 240)
	summary, cut := TruncateGraphemes(strings.TrimSpace(r.summary), 1600)
	if cut {
		v.Truncation["summary"] = map[string]any{"reason": "max_graphemes", "limit": 1600, "original": len([]rune(r.summary))}
	}
	descParts := nonEmptyStrings([]string{strings.ToLower(r.severity), strings.ToLower(r.status), firstLineText(r.summary, 160)})
	v.Label = label
	v.Description = strings.Join(descParts, " · ")
	v.TypeLabelKey = "mention.finding.kind"
	v.Facets = map[string]any{}
	if r.severity != "" {
		v.Facets["severity"] = strings.ToLower(r.severity)
	}
	if r.status != "" {
		v.Facets["status"] = strings.ToLower(r.status)
	}
	v.Facets["finding_id"] = r.findingID
	if len(affected) > 20 {
		affected = affected[:20]
		v.Truncation["affected_objects"] = map[string]any{"reason": "max_items", "limit": 20}
	}
	v.AgentPayload = map[string]any{
		"entity_kind":      EntityKindFinding,
		"resource_ref_id":  v.ResourceRefID,
		"title":            label,
		"vulnclass":        r.vulnClass,
		"severity":         strings.ToLower(r.severity),
		"status":           strings.ToLower(r.status),
		"summary":          summary,
		"affected_objects": affected,
		"affected_count":   len(affected),
	}
}

type companyViewRow struct {
	refID, companyID int64
	name, nkey       string
	scopeRules       []string
	assetCount       int
}

func loadCompanyViewsTx(ctx context.Context, tx *sql.Tx, ids []int64, out map[int64]*effectiveMentionView) error {
	rows, err := tx.QueryContext(ctx, `
SELECT m.resource_ref_id, c.id, c.name, c.nkey
FROM resource_ref_companies m
JOIN companies c ON c.id=m.company_id
WHERE m.resource_ref_id=ANY($1::bigint[])`, ids)
	if err != nil {
		return err
	}
	items := map[int64]*companyViewRow{}
	companyIDs := []int64{}
	for rows.Next() {
		var r companyViewRow
		if err := rows.Scan(&r.refID, &r.companyID, &r.name, &r.nkey); err != nil {
			rows.Close()
			return err
		}
		items[r.refID] = &r
		companyIDs = append(companyIDs, r.companyID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(companyIDs) == 0 {
		return nil
	}
	srows, err := tx.QueryContext(ctx, `
SELECT company_id, kind, COALESCE(domain,''), COALESCE(net::text,''), COALESCE(value,'')
FROM company_scope WHERE company_id=ANY($1::bigint[]) ORDER BY company_id, id`, companyIDs)
	if err != nil {
		return err
	}
	scopesByCompany := map[int64][]string{}
	for srows.Next() {
		var cid int64
		var kind, domain, net, value string
		if err := srows.Scan(&cid, &kind, &domain, &net, &value); err != nil {
			srows.Close()
			return err
		}
		raw := mentionFirstNonEmpty(domain, net, value, kind)
		if raw != "" {
			scopesByCompany[cid] = append(scopesByCompany[cid], kind+":"+raw)
		}
	}
	if err := srows.Err(); err != nil {
		srows.Close()
		return err
	}
	srows.Close()
	crows, err := tx.QueryContext(ctx, `SELECT company_id, count(*) FROM assets WHERE company_id=ANY($1::bigint[]) GROUP BY company_id`, companyIDs)
	if err != nil {
		return err
	}
	counts := map[int64]int{}
	for crows.Next() {
		var cid int64
		var count int
		if err := crows.Scan(&cid, &count); err != nil {
			crows.Close()
			return err
		}
		counts[cid] = count
	}
	if err := crows.Err(); err != nil {
		crows.Close()
		return err
	}
	crows.Close()
	for _, r := range items {
		v := out[r.refID]
		if v == nil {
			continue
		}
		v.Label, _ = TruncateGraphemes(strings.TrimSpace(r.name), 240)
		r.scopeRules = scopesByCompany[r.companyID]
		r.assetCount = counts[r.companyID]
		v.Description, _ = TruncateGraphemes(r.nkey, 240)
		v.TypeLabelKey = "mention.company.kind"
		v.Facets = map[string]any{
			"status":      "active",
			"company_id":  r.companyID,
			"asset_count": r.assetCount,
			"scope_count": len(r.scopeRules),
		}
		safeScopes := append([]string(nil), r.scopeRules...)
		if len(safeScopes) > 20 {
			safeScopes = safeScopes[:20]
			v.Truncation["scope"] = map[string]any{"reason": "max_items", "limit": 20, "original": len(r.scopeRules)}
		}
		v.AgentPayload = map[string]any{
			"entity_kind":         EntityKindCompany,
			"resource_ref_id":     v.ResourceRefID,
			"name":                v.Label,
			"status":              "active",
			"scope_count":         len(r.scopeRules),
			"scope_summary":       safeScopes,
			"visible_asset_count": r.assetCount,
		}
	}
	return nil
}

type assetViewMeta struct {
	refID, assetRefID int64
	plane, kind       string
	refKey            string
	displayName       string
	owner             MentionOwnerScope
}

func loadAssetViewsTx(ctx context.Context, tx *sql.Tx, ids []int64, out map[int64]*effectiveMentionView) error {
	rows, err := tx.QueryContext(ctx, `
SELECT m.resource_ref_id, a.id, a.plane, a.kind, COALESCE(a.ref_key,''), COALESCE(a.display_name,''),
       COALESCE(os.kind,'unassigned'), COALESCE(os.company_id,0), COALESCE(c.name,'')
FROM resource_ref_assets m
JOIN asset_refs a ON a.id=m.asset_ref_id
JOIN asset_owner_scopes os ON os.id=a.owner_scope_id
LEFT JOIN companies c ON c.id=os.company_id
WHERE m.resource_ref_id=ANY($1::bigint[])`, ids)
	if err != nil {
		return err
	}
	metas := map[int64]*assetViewMeta{}
	byKind := map[string][]*assetViewMeta{}
	needsMeta := []int64{}
	for rows.Next() {
		var m assetViewMeta
		if err := rows.Scan(&m.refID, &m.assetRefID, &m.plane, &m.kind, &m.refKey, &m.displayName,
			&m.owner.Kind, &m.owner.CompanyID, &m.owner.Label); err != nil {
			rows.Close()
			return err
		}
		copy := m
		metas[m.refID] = &copy
		byKind[m.plane+":"+m.kind] = append(byKind[m.plane+":"+m.kind], &copy)
		needsMeta = append(needsMeta, m.assetRefID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(metas) == 0 {
		return nil
	}
	fieldsByRef := map[int64]map[string]any{}
	for key, group := range byKind {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			continue
		}
		refIDs := make([]int64, 0, len(group))
		for _, item := range group {
			refIDs = append(refIDs, item.assetRefID)
		}
		fields, err := loadAssetFieldWhitelistTx(ctx, tx, parts[0], parts[1], refIDs)
		if err != nil {
			return err
		}
		for refID, value := range fields {
			fieldsByRef[refID] = value
		}
	}
	for _, m := range metas {
		v := out[m.refID]
		if v == nil {
			continue
		}
		fields := fieldsByRef[m.assetRefID]
		fillAssetView(v, m, fields)
	}
	return nil
}

func loadAssetFieldWhitelistTx(ctx context.Context, tx *sql.Tx, plane, kind string, refIDs []int64) (map[int64]map[string]any, error) {
	var query string
	switch {
	case plane == AssetPlaneExternal:
		query = `
SELECT r.id, jsonb_build_object(
  'type', COALESCE(a.type,''),
  'domain', COALESCE(a.domain,''),
  'root_domain', COALESCE(a.root_domain,''),
  'ip', COALESCE(a.ip,''),
  'url', COALESCE(a.url,''),
  'app_name', COALESCE(a.app_name,''),
  'bundle_id', COALESCE(a.bundle_id,''),
  'page_title', COALESCE(a.page_title,''),
  'service_name', COALESCE(a.service_name,''),
  'service_product', COALESCE(a.service_product,''),
  'service_version', COALESCE(a.service_version,''),
  'port', a.port,
  'method', COALESCE(a.method,''),
  'last_seen', a.last_seen,
  'source_kind', COALESCE(a.primary_source_kind,'')
)
FROM asset_refs r JOIN assets a ON a.id=r.local_id
WHERE r.id=ANY($1::bigint[]) AND r.plane='external'`
	case plane == AssetPlaneIntranet && kind == "host":
		query = `SELECT ref_id, jsonb_build_object('hostname',hostname,'fqdn',fqdn,'ip_addresses',to_jsonb(ip_addresses),'operating_system',operating_system,'join_state',join_state,'critical_roles',to_jsonb(critical_roles),'status',status) FROM intranet_hosts WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "identity":
		query = `SELECT ref_id, jsonb_build_object('username',username,'upn',upn,'sid',sid,'display_name',display_name,'identity_source',identity_source,'subtype',subtype,'roles',to_jsonb(roles),'is_admin',is_admin,'status',status) FROM intranet_identities WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "service":
		query = `SELECT ref_id, jsonb_build_object('service_name',service_name,'product',product,'version',version,'protocol',protocol,'port',port,'status',status) FROM intranet_services WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "app":
		query = `SELECT ref_id, jsonb_build_object('name',name,'url',url,'sub_type',sub_type,'tech_stack',to_jsonb(tech_stack),'status',status) FROM intranet_apps WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "endpoint":
		query = `SELECT ref_id, jsonb_build_object('method',method,'path',path,'url',url,'status',status) FROM intranet_endpoints WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "ad_domain":
		query = `SELECT ref_id, jsonb_build_object('fqdn',fqdn,'netbios',netbios,'domain_sid',domain_sid,'status',status) FROM ad_domains WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneIntranet && kind == "ad_forest":
		query = `SELECT ref_id, jsonb_build_object('name',name,'root_domain',root_domain,'forest_root_sid',forest_root_sid,'status',status) FROM ad_forests WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneCloud && kind == "aad_tenant":
		query = `SELECT ref_id, jsonb_build_object('display_name',display_name,'tenant_id',tenant_id,'verified_domains',to_jsonb(verified_domains),'cloud_environment',cloud_environment,'service_provider',service_provider,'status',sync_status) FROM cloud_tenants WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneCloud && kind == "identity_principal":
		query = `SELECT ref_id, jsonb_build_object('display_name',display_name,'upn',upn,'object_id',object_id,'identity_kind',identity_kind,'origin',origin,'roles',to_jsonb(roles),'status',status) FROM cloud_identities WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneCloud && kind == "app_sp":
		query = `SELECT ref_id, jsonb_build_object('display_name',display_name,'app_id',app_id,'app_sub_type',app_sub_type,'publisher',publisher,'consent_state',consent_state,'status',status) FROM cloud_applications WHERE ref_id=ANY($1::bigint[])`
	case plane == AssetPlaneCloud && kind == "device":
		query = `SELECT ref_id, jsonb_build_object('display_name',display_name,'hostname',hostname,'device_id',device_id,'management_state',management_state,'compliance_state',compliance_state,'ip_addresses',to_jsonb(ip_addresses),'status',status) FROM cloud_devices WHERE ref_id=ANY($1::bigint[])`
	default:
		return map[int64]map[string]any{}, nil
	}
	rows, err := tx.QueryContext(ctx, query, refIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]any{}
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		out[id] = fields
	}
	return out, rows.Err()
}

func fillAssetView(v *effectiveMentionView, m *assetViewMeta, fields map[string]any) {
	if v == nil || m == nil {
		return
	}
	if fields == nil {
		fields = map[string]any{}
		v.Lifecycle = MentionLifecycleDeleted
	}
	status := strings.ToLower(fmt.Sprint(fields["status"]))
	if status == "deleted" {
		v.Lifecycle = MentionLifecycleDeleted
	}
	if status == "stale" || status == "error" || status == "configured_not_synced" || status == "syncing" {
		v.Freshness = MentionFreshnessStale
	}
	label := assetLabel(m, fields)
	label, _ = TruncateGraphemes(label, 240)
	description := assetDescription(m, fields, label)
	description, _ = TruncateGraphemes(description, 480)
	v.Label = label
	v.Description = description
	v.TypeLabelKey = "mention.asset.kind." + m.kind
	v.OwnerScope = &m.owner
	v.Facets = map[string]any{
		"plane":      m.plane,
		"asset_kind": m.kind,
		"asset_id":   m.assetRefID,
	}
	if status != "" {
		v.Facets["lifecycle_status"] = status
		if status != "active" && status != "deleted" && status != "stale" {
			v.Facets["status"] = status
		}
	}
	// Keep only compact, explicitly selected attributes in the model payload.
	attrs := map[string]any{}
	for key, value := range fields {
		if key == "type" || key == "status" || key == "last_seen" || key == "source_kind" {
			continue
		}
		safe := sanitizeSnapshotValue(value, &v.Truncation, key)
		if safe != nil {
			attrs[key] = safe
		}
	}
	v.AgentPayload = map[string]any{
		"entity_kind":     EntityKindAsset,
		"resource_ref_id": v.ResourceRefID,
		"plane":           m.plane,
		"asset_kind":      m.kind,
		"display_name":    label,
		"lifecycle":       v.Lifecycle,
		"freshness":       v.Freshness,
		"owner_scope":     m.owner,
		"attributes":      attrs,
	}
}

func assetLabel(m *assetViewMeta, fields map[string]any) string {
	for _, key := range []string{"app_name", "page_title", "display_name", "fqdn", "hostname", "domain", "ip", "url", "service_name", "name", "tenant_id", "upn", "device_id", "object_id", "app_id", "method"} {
		if s := strings.TrimSpace(fmt.Sprint(fields[key])); s != "" && s != "<nil>" {
			return s
		}
	}
	if strings.TrimSpace(m.displayName) != "" {
		return m.displayName
	}
	return m.refKey
}

func assetDescription(m *assetViewMeta, fields map[string]any, label string) string {
	values := []string{m.plane, m.kind}
	for _, key := range []string{"domain", "ip", "fqdn", "hostname", "url", "upn", "type", "product", "version", "status"} {
		s := strings.TrimSpace(fmt.Sprint(fields[key]))
		if s == "" || s == "<nil>" || s == label {
			continue
		}
		values = append(values, s)
	}
	if m.owner.Label != "" {
		values = append(values, m.owner.Label)
	}
	return strings.Join(nonEmptyStrings(values), " · ")
}

func sanitizeSnapshotValue(value any, truncation *map[string]any, key string) any {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		s, cut := TruncateGraphemes(v, 1200)
		if cut {
			(*truncation)[key] = map[string]any{"reason": "max_graphemes", "limit": 1200, "original": utf8.RuneCountInString(v)}
		}
		return s
	case float64, bool:
		return v
	case []any:
		limit := 30
		if len(v) > limit {
			(*truncation)[key] = map[string]any{"reason": "max_items", "limit": limit, "original": len(v)}
			v = v[:limit]
		}
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, sanitizeSnapshotValue(item, truncation, key))
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 30 {
			keys = keys[:30]
			(*truncation)[key] = map[string]any{"reason": "max_keys", "limit": 30}
		}
		out := map[string]any{}
		for _, k := range keys {
			if lower := strings.ToLower(k); strings.Contains(lower, "password") || strings.Contains(lower, "token") ||
				strings.Contains(lower, "secret") || strings.Contains(lower, "credential") || strings.Contains(lower, "cookie") {
				continue
			}
			out[k] = sanitizeSnapshotValue(v[k], truncation, key+"."+k)
		}
		return out
	default:
		return fmt.Sprint(v)
	}
}

func firstLineText(value string, max int) string {
	value = strings.TrimSpace(value)
	if i := strings.IndexAny(value, "\r\n"); i >= 0 {
		value = value[:i]
	}
	value, _ = TruncateGraphemes(value, max)
	return value
}

func mentionFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func buildMentionPreview(v *effectiveMentionView) MentionPreview {
	facets := cloneMap(v.Facets)
	if facets == nil {
		facets = map[string]any{}
	}
	badges := []MentionBadge{}
	if v.Freshness == MentionFreshnessStale {
		badges = append(badges, MentionBadge{Code: "stale"})
	}
	p := MentionPreview{
		SourceRef:  MentionCanonicalRef(v.EntityKind, v.ResourceRefID),
		Display:    MentionDisplay{KindLabelKey: "mention.kind." + v.EntityKind, TypeLabelKey: v.TypeLabelKey, Label: v.Label, Description: v.Description},
		Facets:     facets,
		OwnerScope: v.OwnerScope,
		Lifecycle:  v.Lifecycle,
		Freshness:  v.Freshness,
		Badges:     badges,
	}
	type hashProjection struct {
		SchemaVersion int                `json:"schema_version"`
		SourceRef     SourceRef          `json:"source_ref"`
		Display       MentionDisplay     `json:"display"`
		Facets        map[string]any     `json:"facets"`
		OwnerScope    *MentionOwnerScope `json:"owner_scope,omitempty"`
		Lifecycle     string             `json:"lifecycle"`
		Freshness     string             `json:"freshness"`
		Badges        []MentionBadge     `json:"badges"`
	}
	b, _ := json.Marshal(hashProjection{
		SchemaVersion: MentionSearchSchemaVersion,
		SourceRef:     p.SourceRef,
		Display:       p.Display,
		Facets:        p.Facets,
		OwnerScope:    p.OwnerScope,
		Lifecycle:     p.Lifecycle,
		Freshness:     p.Freshness,
		Badges:        p.Badges,
	})
	p.PreviewHash = sha256Prefix(b)
	return p
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	b, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func sha256Prefix(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func makeMentionSnapshot(original SourceRef, canonical SourceRef, resolution string, view *effectiveMentionView) (resolvedMention, error) {
	preview := buildMentionPreview(view)
	displayMeta := map[string]any{
		"display":     preview.Display,
		"facets":      preview.Facets,
		"owner_scope": preview.OwnerScope,
	}
	displayBytes, err := json.Marshal(displayMeta)
	if err != nil {
		return resolvedMention{}, err
	}
	payloadBytes, err := json.Marshal(view.AgentPayload)
	if err != nil {
		return resolvedMention{}, err
	}
	if len(payloadBytes) > MaxMentionSnapshotPayloadSize {
		return resolvedMention{}, mentionError("mention_context_too_large", "mention.error.context_too_large", MentionInputProblem{MentionID: "", Reason: "snapshot_too_large"})
	}
	truncBytes, err := json.Marshal(view.Truncation)
	if err != nil {
		return resolvedMention{}, err
	}
	payloadHash := sha256Prefix(payloadBytes)
	envelopeForHash := struct {
		SchemaVersion  int             `json:"schema_version"`
		EntityKind     string          `json:"entity_kind"`
		ResourceRefID  int64           `json:"resource_ref_id"`
		CanonicalRefID int64           `json:"canonical_ref_id"`
		Lifecycle      string          `json:"lifecycle"`
		Freshness      string          `json:"freshness"`
		AgentPayload   json.RawMessage `json:"agent_payload"`
		Truncation     json.RawMessage `json:"truncation"`
	}{
		SchemaVersion:  MentionSnapshotSchemaVersion,
		EntityKind:     view.EntityKind,
		ResourceRefID:  original.ResourceRefID,
		CanonicalRefID: canonical.ResourceRefID,
		Lifecycle:      view.Lifecycle,
		Freshness:      view.Freshness,
		AgentPayload:   payloadBytes,
		Truncation:     truncBytes,
	}
	hashBytes, _ := json.Marshal(envelopeForHash)
	snapshot := MentionSnapshotRow{
		SchemaVersion:   MentionSnapshotSchemaVersion,
		EntityKind:      view.EntityKind,
		ResourceRefID:   original.ResourceRefID,
		CanonicalRefID:  canonical.ResourceRefID,
		Lifecycle:       view.Lifecycle,
		Freshness:       view.Freshness,
		DisplayLabel:    preview.Display.Label,
		DisplayMetadata: displayBytes,
		AgentPayload:    payloadBytes,
		PayloadSHA256:   payloadHash,
		SnapshotHash:    sha256Prefix(hashBytes),
		Truncation:      truncBytes,
	}
	_ = resolution
	return resolvedMention{
		CanonicalRef:   canonical,
		ResourceRefID:  original.ResourceRefID,
		CanonicalRefID: canonical.ResourceRefID,
		Preview:        preview,
		View:           view,
		Snapshot:       snapshot,
	}, nil
}

func resolveMentionsTx(ctx context.Context, tx *sql.Tx, selections []MentionSelection, actorID int64) ([]resolvedMention, error) {
	_ = actorID
	out := make([]resolvedMention, 0, len(selections))
	problems := make([]MentionInputProblem, 0)
	for _, selection := range selections {
		originalID, entityKind, resolvedSource, ok, err := lookupPermanentSourceRefTx(ctx, tx, selection.SourceRef)
		if err != nil {
			return nil, err
		}
		if !ok {
			problems = append(problems, MentionInputProblem{MentionID: selection.MentionID, Reason: "unavailable"})
			continue
		}
		originalState, err := readResourceRefStateTx(ctx, tx, originalID)
		if err != nil {
			return nil, err
		}
		if originalState.lifecycle == MentionLifecycleDeleted || originalState.lifecycle == MentionLifecycleRedacted {
			problems = append(problems, MentionInputProblem{MentionID: selection.MentionID, Reason: originalState.lifecycle})
			continue
		}
		canonicalID := originalID
		if originalState.lifecycle == MentionLifecycleMerged {
			canonicalID, err = followCanonicalRefTx(ctx, tx, originalID)
			if err != nil {
				return nil, err
			}
			if canonicalID <= 0 {
				problems = append(problems, MentionInputProblem{MentionID: selection.MentionID, Reason: "unavailable"})
				continue
			}
		}
		canonicalState, err := readResourceRefStateTx(ctx, tx, canonicalID)
		if err != nil {
			return nil, err
		}
		if canonicalState.lifecycle != MentionLifecycleActive {
			problems = append(problems, MentionInputProblem{MentionID: selection.MentionID, Reason: "unavailable"})
			continue
		}
		views, err := loadEffectiveMentionViewsTx(ctx, tx, []int64{canonicalID})
		if err != nil {
			return nil, err
		}
		view := views[canonicalID]
		if view == nil || view.Lifecycle != MentionLifecycleActive {
			problems = append(problems, MentionInputProblem{MentionID: selection.MentionID, Reason: "unavailable"})
			continue
		}
		canonical := MentionCanonicalRef(entityKind, canonicalID)
		resolution := MentionResolutionResolved
		if originalState.lifecycle == MentionLifecycleMerged {
			resolution = MentionResolutionMergedNotice
		}
		resolved, err := makeMentionSnapshot(resolvedSource, canonical, resolution, view)
		if err != nil {
			var inputErr *MentionInputError
			if errors.As(err, &inputErr) {
				if len(inputErr.Details) == 0 {
					inputErr.Details = []MentionInputProblem{{MentionID: selection.MentionID, Reason: "context_too_large"}}
				} else {
					inputErr.Details[0].MentionID = selection.MentionID
				}
			}
			return nil, err
		}
		resolved.Selection = selection
		resolved.SourceRef = resolvedSource
		resolved.ResourceRefID = originalID
		if selection.SelectedHash != "" && selection.SelectedHash != resolved.Preview.PreviewHash && resolution == MentionResolutionResolved {
			resolution = MentionResolutionUpdatedNotice
		}
		resolved.Resolution = resolution
		out = append(out, resolved)
	}
	if len(problems) > 0 {
		return nil, &MentionInputError{Code: "mention_unavailable", MessageKey: "mention.error.unavailable", Details: problems}
	}
	return out, nil
}

type refState struct {
	lifecycle   string
	canonicalID int64
}

func readResourceRefStateTx(ctx context.Context, tx *sql.Tx, id int64) (refState, error) {
	var state refState
	var canonical sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT lifecycle, canonical_ref_id FROM resource_ref_state WHERE resource_ref_id=$1`, id).Scan(&state.lifecycle, &canonical)
	if errors.Is(err, sql.ErrNoRows) {
		return refState{}, nil
	}
	if err != nil {
		return state, err
	}
	if canonical.Valid {
		state.canonicalID = canonical.Int64
	}
	return state, nil
}

func followCanonicalRefTx(ctx context.Context, tx *sql.Tx, start int64) (int64, error) {
	seen := map[int64]bool{start: true}
	cur := start
	for i := 0; i < 16; i++ {
		state, err := readResourceRefStateTx(ctx, tx, cur)
		if err != nil {
			return 0, err
		}
		if state.lifecycle != MentionLifecycleMerged {
			return cur, nil
		}
		if state.canonicalID <= 0 || seen[state.canonicalID] {
			return 0, nil
		}
		seen[state.canonicalID] = true
		cur = state.canonicalID
	}
	return 0, nil
}

func lookupPermanentSourceRefTx(ctx context.Context, tx *sql.Tx, ref SourceRef) (originalID int64, entityKind string, persisted SourceRef, ok bool, err error) {
	if ref.ResourceRefID > 0 {
		err = tx.QueryRowContext(ctx, `SELECT id, entity_kind FROM resource_refs WHERE id=$1`, ref.ResourceRefID).Scan(&originalID, &entityKind)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", SourceRef{}, false, nil
		}
		if err != nil {
			return 0, "", SourceRef{}, false, err
		}
		if ref.EntityKind != "" && ref.EntityKind != entityKind {
			return 0, "", SourceRef{}, false, nil
		}
		return originalID, entityKind, MentionCanonicalRef(entityKind, originalID), true, nil
	}
	switch ref.EntityKind {
	case EntityKindFinding:
		err = tx.QueryRowContext(ctx, `SELECT resource_ref_id FROM resource_ref_findings WHERE finding_id=$1`, ref.LegacyID).Scan(&originalID)
		entityKind = EntityKindFinding
	case EntityKindCompany:
		err = tx.QueryRowContext(ctx, `SELECT resource_ref_id FROM resource_ref_companies WHERE company_id=$1`, ref.LegacyID).Scan(&originalID)
		entityKind = EntityKindCompany
	case EntityKindAsset:
		var plane, kind string
		err = tx.QueryRowContext(ctx, `
SELECT m.resource_ref_id, r.plane, r.kind
FROM asset_refs r JOIN resource_ref_assets m ON m.asset_ref_id=r.id
WHERE r.plane='external' AND r.local_id=$1`, ref.LegacyID).Scan(&originalID, &plane, &kind)
		entityKind = EntityKindAsset
		if err == nil && ref.LegacyKind != "" && ref.LegacyKind != "asset" && !legacyKindMatches(ref.LegacyKind, kind) {
			return 0, "", SourceRef{}, false, nil
		}
		if err == nil {
			kind = legacyAssetKind[ref.LegacyKind]
			if ref.LegacyKind == "asset" {
				kind = ""
			}
			persisted = SourceRef{EntityKind: EntityKindAsset, ResourceRefID: originalID}
		}
	default:
		return 0, "", SourceRef{}, false, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", SourceRef{}, false, nil
	}
	if err != nil {
		return 0, "", SourceRef{}, false, err
	}
	if persisted.ResourceRefID == 0 {
		persisted = MentionCanonicalRef(entityKind, originalID)
	}
	return originalID, entityKind, persisted, true, nil
}

func legacyKindMatches(requested, actual string) bool {
	actual = strings.ToLower(actual)
	requested = strings.ToLower(requested)
	if requested == actual {
		return true
	}
	if requested == "domain" || requested == "root_domain" {
		return actual == "domain" || actual == "root_domain"
	}
	return false
}

type MentionCurrentStatus struct {
	MentionID           string          `json:"mention_id"`
	Status              string          `json:"status"`
	CanonicalRef        SourceRef       `json:"canonical_ref"`
	SentDisplay         MentionDisplay  `json:"sent_display"`
	Current             *MentionPreview `json:"current,omitempty"`
	Updated             bool            `json:"updated"`
	ResolvedPreviewHash string          `json:"resolved_preview_hash"`
	SnapshotHash        string          `json:"snapshot_hash"`
}

type MessageMentionStatus struct {
	MessageUID string                 `json:"message_uid"`
	Mentions   []MentionCurrentStatus `json:"mentions"`
}

func (d *DB) CurrentMentionStatuses(ctx context.Context, messageUIDs []string, actorID int64) ([]MessageMentionStatus, error) {
	_ = actorID
	cleaned := nonEmptyStrings(messageUIDs)
	if len(cleaned) > 200 {
		return nil, mentionError("invalid_content", "mention.error.too_many_messages")
	}
	for _, id := range cleaned {
		if _, err := uuid.Parse(id); err != nil {
			return nil, mentionError("invalid_content", "mention.error.invalid_message_uid")
		}
	}
	tx, err := d.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
SELECT b.message_uid::text, b.mention_id, b.canonical_ref::text, b.resolved_preview_hash,
       s.snapshot_hash, COALESCE(s.display_label,''), s.display_metadata::text
FROM message_bindings b
JOIN mention_snapshots s ON s.id=b.snapshot_id
WHERE b.message_uid::text=ANY($1::text[])
ORDER BY b.message_uid::text, b.first_ordinal, b.mention_id`, cleaned)
	if err != nil {
		return nil, err
	}
	type rowData struct {
		messageUID, mentionID, canonicalJSON, resolvedHash, snapshotHash, displayLabel, displayMeta string
	}
	all := []rowData{}
	canonicalIDs := map[int64]bool{}
	originalIDs := map[int64]bool{}
	for rows.Next() {
		var r rowData
		if err := rows.Scan(&r.messageUID, &r.mentionID, &r.canonicalJSON, &r.resolvedHash, &r.snapshotHash, &r.displayLabel, &r.displayMeta); err != nil {
			rows.Close()
			return nil, err
		}
		var canonical SourceRef
		_ = json.Unmarshal([]byte(r.canonicalJSON), &canonical)
		if canonical.ResourceRefID > 0 {
			canonicalIDs[canonical.ResourceRefID] = true
			originalIDs[canonical.ResourceRefID] = true
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Follow any aliases added after the message was sent.
	stateByID := map[int64]refState{}
	for id := range canonicalIDs {
		st, err := readResourceRefStateTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		stateByID[id] = st
		if st.lifecycle == MentionLifecycleMerged {
			target, err := followCanonicalRefTx(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			if target > 0 {
				originalIDs[target] = true
			}
		}
	}
	ids := make([]int64, 0, len(originalIDs))
	for id := range originalIDs {
		ids = append(ids, id)
	}
	views, err := loadEffectiveMentionViewsTx(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	grouped := map[string][]MentionCurrentStatus{}
	for _, r := range all {
		var canonical SourceRef
		_ = json.Unmarshal([]byte(r.canonicalJSON), &canonical)
		var meta struct {
			Display    MentionDisplay     `json:"display"`
			Facets     map[string]any     `json:"facets"`
			OwnerScope *MentionOwnerScope `json:"owner_scope"`
		}
		_ = json.Unmarshal([]byte(r.displayMeta), &meta)
		if r.displayLabel == "" {
			meta.Display.Label = ""
		}
		item := MentionCurrentStatus{
			MentionID:           r.mentionID,
			CanonicalRef:        canonical,
			SentDisplay:         meta.Display,
			ResolvedPreviewHash: r.resolvedHash,
			SnapshotHash:        r.snapshotHash,
		}
		st, hasState := stateByID[canonical.ResourceRefID]
		if !hasState {
			item.Status = "unavailable"
		} else {
			switch st.lifecycle {
			case MentionLifecycleActive:
				if view := views[canonical.ResourceRefID]; view == nil || view.Lifecycle != MentionLifecycleActive {
					item.Status = "unavailable"
				} else {
					current := buildMentionPreview(view)
					item.Current = &current
					item.Status = view.Freshness
					if item.Status == MentionFreshnessFresh {
						item.Status = MentionLifecycleActive
					}
					item.Updated = current.PreviewHash != r.resolvedHash
				}
			case MentionLifecycleMerged:
				targetID, err := followCanonicalRefTx(ctx, tx, canonical.ResourceRefID)
				if err != nil {
					return nil, err
				}
				item.Status = MentionLifecycleMerged
				if view := views[targetID]; targetID > 0 && view != nil && view.Lifecycle == MentionLifecycleActive {
					current := buildMentionPreview(view)
					item.Current = &current
					item.CanonicalRef = current.SourceRef
					item.Updated = true
				}
			case MentionLifecycleDeleted:
				item.Status = MentionLifecycleDeleted
			case MentionLifecycleRedacted:
				item.Status = MentionLifecycleRedacted
				item.SentDisplay.Label = ""
				item.SentDisplay.Description = ""
				item.Current = nil
			default:
				item.Status = "unavailable"
			}
		}
		grouped[r.messageUID] = append(grouped[r.messageUID], item)
	}
	out := make([]MessageMentionStatus, 0, len(cleaned))
	for _, uid := range cleaned {
		out = append(out, MessageMentionStatus{MessageUID: uid, Mentions: grouped[uid]})
	}
	return out, tx.Commit()
}
