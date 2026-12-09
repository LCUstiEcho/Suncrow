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
	if companyID > 0 {
		args = append(args, companyID)
		return fmt.Sprintf(" AND company_id = $%d", len(args)), args
	}
	if unassigned {
		return " AND company_id IS NULL", args
	}
	return "", args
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
	return out, total, rows.Err()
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
		where := `COALESCE(` + alias + `quality,'ok') = 'ok'
AND (
    ` + alias + `root_domain = $1
    OR (` + alias + `domain = $1 AND ` + alias + `type IN ('root_domain','subdomain','service','endpoint'))
)`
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
	if len(ips) > 0 {
		ipArgs := []any{marshalStringArray(ips)}
		ipWhere := `type='ip' AND COALESCE(quality,'ok') = 'ok' AND ip = ANY($1::text[])`
		if companyID > 0 {
			ipArgs = append(ipArgs, companyID)
			ipWhere += fmt.Sprintf(" AND company_id = $%d", len(ipArgs))
		} else if unassigned {
			ipWhere += " AND company_id IS NULL"
		}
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
