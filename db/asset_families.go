package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// AssetFamilySummary is one root-domain family in the asset inventory. A family
// groups the root domain, its subdomains, HTTP services, endpoints and the IPs
// those services resolve to.
type AssetFamilySummary struct {
	RootDomain      string   `json:"root_domain"`
	RootDomainCount int      `json:"root_domain_count"`
	SubdomainCount  int      `json:"subdomain_count"`
	ServiceCount    int      `json:"service_count"`
	EndpointCount   int      `json:"endpoint_count"`
	IPCount         int      `json:"ip_count"`
	Total           int      `json:"total"`
	Sources         []string `json:"sources"`
	LastSeen        string   `json:"last_seen"`
}

// AssetFamilySource is the provenance matrix for one family: how many distinct
// assets and observations each source contributed.
type AssetFamilySource struct {
	SourceKind       string `json:"source_kind"`
	AssetCount       int    `json:"asset_count"`
	ObservationCount int    `json:"observation_count"`
}

// AssetFamilyDetail is the drill-down payload for one family. Assets is bounded
// per type; Counts and IPCount remain exact.
type AssetFamilyDetail struct {
	RootDomain string              `json:"root_domain"`
	Counts     map[string]int      `json:"counts"`
	IPCount    int                 `json:"ip_count"`
	Total      int                 `json:"total"`
	LastSeen   string              `json:"last_seen"`
	Sources    []AssetFamilySource `json:"sources"`
	Assets     []*Asset            `json:"assets"`
}

func assetFamilyScope(companyID int64, unassigned bool, args []any) (string, []any) {
	return assetScopePredicate("", companyID, unassigned, args)
}

func assetScopePredicate(alias string, companyID int64, unassigned bool, args []any) (string, []any) {
	prefix := ""
	tableAlias := "assets"
	if alias != "" {
		prefix = alias
		tableAlias = strings.TrimSuffix(alias, ".")
	}
	archived := " AND NOT " + assetArchivedPredicateSQL(tableAlias)
	if companyID > 0 {
		args = append(args, companyID)
		return fmt.Sprintf(" AND %scompany_id = $%d", prefix, len(args)) + archived, args
	}
	if unassigned {
		return " AND " + prefix + "company_id IS NULL" + archived, args
	}
	return archived, args
}

// ListAssetFamilies returns root-domain families ordered by most recent
// observation. search matches the family key case-insensitively.
func (s *AssetStore) ListAssetFamilies(ctx context.Context, companyID int64, unassigned bool, search string, limit, offset int) ([]AssetFamilySummary, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{
		"COALESCE(quality,'ok') = 'ok'",
		"type IN ('root_domain','subdomain','service','endpoint')",
		"COALESCE(NULLIF(root_domain,''), NULLIF(domain,''), '') <> ''",
	}
	args := []any{}
	if clause, next := assetFamilyScope(companyID, unassigned, args); clause != "" {
		where = append(where, strings.TrimPrefix(clause, " AND "))
		args = next
	}
	if q := strings.TrimSpace(search); q != "" {
		args = append(args, "%"+q+"%")
		where = append(where, fmt.Sprintf(
			"COALESCE(NULLIF(root_domain,''), NULLIF(domain,''), '') ILIKE $%d", len(args)))
	}
	base := `
SELECT type,
       COALESCE(NULLIF(root_domain,''), NULLIF(domain,''), '') AS family_key,
       COALESCE(ip,'') AS ip,
       COALESCE(primary_source_kind,'') AS source_kind,
       last_seen
FROM assets
WHERE ` + strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT family_key FROM (`+base+`) scoped GROUP BY family_key) grouped`,
		args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
SELECT family_key,
       count(*)::int AS total,
       count(*) FILTER (WHERE type='root_domain')::int,
       count(*) FILTER (WHERE type='subdomain')::int,
       count(*) FILTER (WHERE type='service')::int,
       count(*) FILTER (WHERE type='endpoint')::int,
       count(DISTINCT ip) FILTER (WHERE ip <> '')::int,
       COALESCE(array_to_json(array_agg(DISTINCT source_kind) FILTER (WHERE source_kind <> '')), '[]'::json)::text,
       COALESCE(max(last_seen)::text,'')
FROM (`+base+`) scoped
	GROUP BY family_key
	ORDER BY max(last_seen) DESC NULLS LAST, family_key
LIMIT $`+fmt.Sprint(len(args)+1)+` OFFSET $`+fmt.Sprint(len(args)+2), listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AssetFamilySummary{}
	for rows.Next() {
		var item AssetFamilySummary
		var sources string
		if err := rows.Scan(
			&item.RootDomain, &item.Total, &item.RootDomainCount, &item.SubdomainCount,
			&item.ServiceCount, &item.EndpointCount, &item.IPCount, &sources, &item.LastSeen,
		); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal([]byte(sources), &item.Sources); err != nil {
			return nil, 0, err
		}
		if item.Sources == nil {
			item.Sources = []string{}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if err := s.fillAssetFamilyIPCounts(ctx, companyID, unassigned, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// fillAssetFamilyIPCounts replaces the direct-resolution count with the full
// related-IP count: IPs observed on family assets plus IP assets whose
// bound_domains point into the family. IP is a shared node, so it stays out of
// Total but is counted here for the family relationship view.
func (s *AssetStore) fillAssetFamilyIPCounts(ctx context.Context, companyID int64, unassigned bool, items []AssetFamilySummary) error {
	if len(items) == 0 {
		return nil
	}
	keys := make([]string, len(items))
	index := make(map[string]int, len(items))
	for i, item := range items {
		keys[i] = item.RootDomain
		index[item.RootDomain] = i
	}
	args := []any{marshalStringArray(keys)}
	directWhere, directArgs := assetScopePredicate("a.", companyID, unassigned, args)
	ipWhere, ipArgs := assetScopePredicate("i.", companyID, unassigned, directArgs)
	rows, err := s.db.QueryContext(ctx, `
WITH keys AS (SELECT unnest($1::text[]) AS key)
SELECT k.key, count(DISTINCT u.ip)::int
FROM keys k
LEFT JOIN LATERAL (
    SELECT a.ip
    FROM assets a
    WHERE COALESCE(a.quality,'ok')='ok'
      AND COALESCE(a.ip,'')<>''
      AND a.type IN ('root_domain','subdomain','service','endpoint')
      AND (a.root_domain = k.key OR a.domain = k.key)`+directWhere+`
    UNION
    SELECT i.ip
    FROM assets i
    WHERE i.type='ip'
      AND COALESCE(i.quality,'ok')='ok'
      AND COALESCE(i.ip,'')<>''`+ipWhere+`
      AND EXISTS (
        SELECT 1 FROM unnest(i.bound_domains) bd
        WHERE bd = k.key OR bd LIKE '%.' || k.key
      )
) u ON true
GROUP BY k.key`, ipArgs...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var count int
		if err := rows.Scan(&key, &count); err != nil {
			return err
		}
		if i, ok := index[key]; ok {
			items[i].IPCount = count
		}
	}
	return rows.Err()
}

// GetAssetFamily returns exact type counts and a bounded sample of each asset
// type for one root-domain family, plus the observed-IP wrappers.
func (s *AssetStore) GetAssetFamily(ctx context.Context, companyID int64, unassigned bool, rootDomain string, perType int) (*AssetFamilyDetail, error) {
	key := DomainKey(rootDomain)
	if key == "" {
		return nil, fmt.Errorf("root domain is required")
	}
	if perType <= 0 || perType > 200 {
		perType = 50
	}
	familyPredicate := func(alias string, queryArgs []any) (string, []any) {
		tableAlias := "assets"
		if alias != "" {
			tableAlias = strings.TrimSuffix(alias, ".")
		}
		where := `COALESCE(` + alias + `quality,'ok') = 'ok'
AND ` + alias + `type IN ('root_domain','subdomain','service','endpoint')
AND (` + alias + `root_domain = $1 OR ` + alias + `domain = $1)
AND NOT ` + assetArchivedPredicateSQL(tableAlias)
		if companyID > 0 {
			queryArgs = append(queryArgs, companyID)
			where += fmt.Sprintf(" AND %scompany_id = $%d", alias, len(queryArgs))
		} else if unassigned {
			where += " AND " + alias + "company_id IS NULL"
		}
		return where, queryArgs
	}
	familyWhere, args := familyPredicate("", []any{key})
	detail := &AssetFamilyDetail{
		RootDomain: key,
	}
	var rootDomainCount, subdomainCount, serviceCount, endpointCount int
	var lastSeen sql.NullString
	if err := s.db.QueryRowContext(ctx, `
SELECT
    count(*) FILTER (WHERE type='root_domain')::int,
    count(*) FILTER (WHERE type='subdomain')::int,
    count(*) FILTER (WHERE type='service')::int,
    count(*) FILTER (WHERE type='endpoint')::int,
    count(DISTINCT ip) FILTER (WHERE COALESCE(ip,'') <> '')::int,
    count(*)::int,
    max(last_seen)::text
FROM assets
WHERE `+familyWhere, args...).Scan(
		&rootDomainCount, &subdomainCount, &serviceCount, &endpointCount,
		&detail.IPCount, &detail.Total, &lastSeen,
	); err != nil {
		return nil, err
	}
	detail.Counts = map[string]int{
		"root_domain": rootDomainCount,
		"subdomain":   subdomainCount,
		"service":     serviceCount,
		"endpoint":    endpointCount,
	}
	if lastSeen.Valid {
		detail.LastSeen = lastSeen.String
	}

	idArgs := append(append([]any{}, args...), perType)
	rows, err := s.db.QueryContext(ctx, `
WITH ranked AS (
    SELECT id, row_number() OVER (PARTITION BY type ORDER BY last_seen DESC, id DESC) AS rn
    FROM assets
    WHERE `+familyWhere+`
)
SELECT id FROM ranked WHERE rn <= $`+fmt.Sprint(len(args)+1)+`
ORDER BY id DESC`, idArgs...)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	assets, err := s.GetByIDs(ids)
	if err != nil {
		return nil, err
	}

	familyIPRows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT ip FROM assets
WHERE `+familyWhere+` AND COALESCE(ip,'') <> ''`, args...)
	if err != nil {
		return nil, err
	}
	ips := []string{}
	for familyIPRows.Next() {
		var ip string
		if err := familyIPRows.Scan(&ip); err != nil {
			familyIPRows.Close()
			return nil, err
		}
		ips = append(ips, ip)
	}
	familyIPRows.Close()
	if err := familyIPRows.Err(); err != nil {
		return nil, err
	}
	directIPs := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		directIPs[ip] = struct{}{}
	}
	ipArgs := []any{marshalStringArray(ips), key}
	ipWhere := `type='ip'
AND COALESCE(quality,'ok') = 'ok'
AND COALESCE(ip,'') <> ''
AND (
    ip = ANY($1::text[])
    OR EXISTS (
        SELECT 1 FROM unnest(bound_domains) bd
        WHERE bd = $2 OR bd LIKE '%.' || $2
    )
)`
	if companyID > 0 {
		ipArgs = append(ipArgs, companyID)
		ipWhere += fmt.Sprintf(" AND company_id = $%d", len(ipArgs))
	} else if unassigned {
		ipWhere += " AND company_id IS NULL"
	}
	var boundOnly int
	if err := s.db.QueryRowContext(ctx, `
SELECT count(*)::int FROM assets
WHERE `+ipWhere+` AND ip <> ALL($1::text[])`, ipArgs...).Scan(&boundOnly); err != nil {
		return nil, err
	}
	detail.IPCount = len(directIPs) + boundOnly

	ipArgs = append(ipArgs, perType)
	ipRows, err := s.db.QueryContext(ctx, `
SELECT id FROM assets WHERE `+ipWhere+`
ORDER BY last_seen DESC, id DESC LIMIT $`+fmt.Sprint(len(ipArgs)), ipArgs...)
	if err != nil {
		return nil, err
	}
	ipIDs := []int64{}
	for ipRows.Next() {
		var id int64
		if err := ipRows.Scan(&id); err != nil {
			ipRows.Close()
			return nil, err
		}
		ipIDs = append(ipIDs, id)
	}
	ipRows.Close()
	if err := ipRows.Err(); err != nil {
		return nil, err
	}
	if len(ipIDs) > 0 {
		ipAssets, err := s.GetByIDs(ipIDs)
		if err != nil {
			return nil, err
		}
		seen := map[int64]struct{}{}
		for _, asset := range assets {
			seen[asset.ID] = struct{}{}
		}
		for _, asset := range ipAssets {
			if _, ok := seen[asset.ID]; ok {
				continue
			}
			assets = append(assets, asset)
		}
	}
	detail.Assets = assets
	if detail.Assets == nil {
		detail.Assets = []*Asset{}
	}

	provenanceWhere, provenanceArgs := familyPredicate("a.", []any{key})
	srcRows, err := s.db.QueryContext(ctx, `
SELECT ap.source_kind, count(DISTINCT ap.asset_id)::int, count(*)::int
FROM asset_provenance ap
JOIN assets a ON a.id = ap.asset_id
WHERE `+provenanceWhere+`
GROUP BY ap.source_kind
ORDER BY count(*) DESC, ap.source_kind`, provenanceArgs...)
	if err != nil {
		return nil, err
	}
	for srcRows.Next() {
		var src AssetFamilySource
		if err := srcRows.Scan(&src.SourceKind, &src.AssetCount, &src.ObservationCount); err != nil {
			srcRows.Close()
			return nil, err
		}
		detail.Sources = append(detail.Sources, src)
	}
	srcRows.Close()
	if err := srcRows.Err(); err != nil {
		return nil, err
	}
	if detail.Sources == nil {
		detail.Sources = []AssetFamilySource{}
	}
	return detail, nil
}
