package db

import "time"

// AssetFacetValue is one selectable value inside a facet group.
type AssetFacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
	// Icon is an optional representative image URL. The favicon dimension uses
	// it so the ranking shows the real site icon instead of only its hash.
	Icon string `json:"icon,omitempty"`
}

// AssetFacetGroup is a named dimension (technology, port, ...) and its most
// common values. The caller decides how a selected value becomes a query.
type AssetFacetGroup struct {
	Key    string            `json:"key"`
	Values []AssetFacetValue `json:"values"`
}

// AssetFacets is the quick-filter payload for one asset tab / company scope.
type AssetFacets struct {
	Groups []AssetFacetGroup `json:"groups"`
	// GeoIPConfigured is false when no MMDB is installed, so the UI can explain
	// why the country group is empty instead of implying the assets have no IP.
	GeoIPConfigured bool `json:"geoip_configured"`
	// PriorityBands is the rating distribution of the same scope, used by the
	// risk-rating filter group. Nil when the caller did not ask for it.
	PriorityBands *AssetPriorityBandCounts `json:"priority_bands,omitempty"`
}

// assetFacetSQL collects every dimension in one pass over the filtered asset
// set, then keeps the top N values per dimension. Values containing a double
// quote are dropped because the DSL tokenizer has no escape sequence for it.
var assetFacetSQL = `
WITH base AS (
    SELECT technologies, tags, web_server, cdn_name, country_code, jarm, port, status_code, service_name, service_type, root_domain,
           record_type, method, category, icp, app_icp, c_segment, primary_source_kind, favicon_mmh3, last_seen
    FROM assets
    WHERE COALESCE(quality, 'ok') = 'ok'
      AND NOT ` + assetArchivedPredicateSQL("assets") + `
      AND ($1 = '' OR type = $1)
      AND ($2 = 0 OR company_id = $2)
      AND (NOT $4::boolean OR company_id IS NULL)
), dims AS (
    SELECT 'technology' AS dim, v AS facet_value
    FROM base, unnest(technologies) AS t(v)
    UNION ALL SELECT 'tag', v FROM base, unnest(tags) AS t(v)
    UNION ALL SELECT 'web_server', web_server FROM base WHERE web_server IS NOT NULL
    UNION ALL SELECT 'cdn_name', cdn_name FROM base WHERE cdn_name IS NOT NULL
    UNION ALL SELECT 'country', country_code FROM base WHERE country_code <> ''
    UNION ALL SELECT 'jarm', jarm FROM base WHERE jarm IS NOT NULL
    UNION ALL SELECT 'c_segment', c_segment::text FROM base WHERE c_segment IS NOT NULL
    UNION ALL SELECT 'port', port::text FROM base WHERE port IS NOT NULL
    UNION ALL SELECT 'status_code', status_code::text FROM base WHERE status_code IS NOT NULL
    UNION ALL SELECT 'service_name', service_name FROM base WHERE service_name IS NOT NULL
    UNION ALL SELECT 'service_type', service_type FROM base WHERE service_type IS NOT NULL
    UNION ALL SELECT 'root_domain', root_domain FROM base
              WHERE root_domain IS NOT NULL AND $1 IN ('subdomain','service','endpoint')
    UNION ALL SELECT 'record_type', record_type FROM base WHERE record_type IS NOT NULL
    UNION ALL SELECT 'method', method FROM base WHERE method IS NOT NULL
    UNION ALL SELECT 'category', category FROM base WHERE category IS NOT NULL
    UNION ALL SELECT 'icp', icp FROM base WHERE icp IS NOT NULL
    UNION ALL SELECT 'app_icp', app_icp FROM base WHERE app_icp IS NOT NULL
    UNION ALL SELECT 'source_kind', primary_source_kind FROM base WHERE primary_source_kind IS NOT NULL
    UNION ALL SELECT 'favicon', favicon_mmh3 FROM base WHERE favicon_mmh3 IS NOT NULL
    UNION ALL SELECT 'freshness', ` + assetFreshnessCaseSQL("last_seen") + ` FROM base
), grouped AS (
    SELECT dim, facet_value, count(*) AS n
    FROM dims
    WHERE facet_value <> ''
      AND length(facet_value) <= 120
      AND position('"' IN facet_value) = 0
    GROUP BY dim, facet_value
), counted AS (
    SELECT dim, facet_value, n,
           row_number() OVER (PARTITION BY dim ORDER BY n DESC, facet_value ASC) AS rn
    FROM grouped
)
SELECT dim, facet_value, n
FROM counted
WHERE rn <= $3
ORDER BY dim, rn`

// FacetCounts returns the quick-filter dimensions for one asset type and
// optional company. typ == "" covers every type; companyID == 0 covers every
// company. limit caps the number of values per dimension (1..50).
func (s *AssetStore) FacetCounts(typ string, companyID int64, limit int) (*AssetFacets, error) {
	return s.FacetCountsScoped(typ, companyID, false, limit)
}

// FacetCountsScoped is FacetCounts with an optional "only unassigned assets"
// scope. companyID and unassigned are mutually exclusive in the HTTP layer.
func (s *AssetStore) FacetCountsScoped(typ string, companyID int64, unassigned bool, limit int) (*AssetFacets, error) {
	if limit <= 0 {
		limit = 12
	} else if limit > 50 {
		limit = 50
	}
	rows, err := s.db.Query(assetFacetSQL, typ, companyID, limit, unassigned)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &AssetFacets{Groups: []AssetFacetGroup{}, GeoIPConfigured: s.db.GeoIPConfigured()}
	index := map[string]int{}
	for rows.Next() {
		var dim, value string
		var count int
		if err := rows.Scan(&dim, &value, &count); err != nil {
			return nil, err
		}
		at, ok := index[dim]
		if !ok {
			at = len(out.Groups)
			index[dim] = at
			out.Groups = append(out.Groups, AssetFacetGroup{Key: dim, Values: []AssetFacetValue{}})
		}
		out.Groups[at].Values = append(out.Groups[at].Values, AssetFacetValue{Value: value, Count: count})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachFaviconIcons(out, typ, companyID, unassigned); err != nil {
		return nil, err
	}
	if err := s.attachRelationKindsFacet(out, typ, companyID, unassigned); err != nil {
		return nil, err
	}
	return out, nil
}

// attachRelationKindsFacet adds the cross-plane relation dimension to the
// external facet sidebar. It keeps the same scope rules as the main facet
// query and the shared relation visibility predicate.
func (s *AssetStore) attachRelationKindsFacet(out *AssetFacets, typ string, companyID int64, unassigned bool) error {
	rows, err := s.db.Query(`
SELECT rel.relation_kind, count(DISTINCT a.id)
FROM assets a
JOIN asset_refs r ON r.plane = 'external' AND r.local_id = a.id
JOIN asset_relations rel
  ON rel.owner_scope_id = r.owner_scope_id
 AND (rel.from_ref_id = r.id OR rel.to_ref_id = r.id)
 AND rel.review_state <> 'rejected'
 AND EXISTS (
     SELECT 1 FROM asset_refs rel_other
     WHERE rel_other.id = CASE WHEN rel.from_ref_id = r.id THEN rel.to_ref_id ELSE rel.from_ref_id END
       AND rel_other.owner_scope_id = rel.owner_scope_id
 )
WHERE COALESCE(a.quality, 'ok') = 'ok'
  AND NOT `+assetArchivedPredicateSQL("a")+`
  AND ($1 = '' OR a.type = $1)
  AND ($2 = 0 OR a.company_id = $2)
  AND (NOT $3::boolean OR a.company_id IS NULL)
GROUP BY rel.relation_kind
ORDER BY count(DISTINCT a.id) DESC, rel.relation_kind ASC`, typ, companyID, unassigned)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]AssetFacetValue, 0)
	for rows.Next() {
		var value AssetFacetValue
		if err := rows.Scan(&value.Value, &value.Count); err != nil {
			return err
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(values) > 0 {
		out.Groups = append(out.Groups, AssetFacetGroup{Key: "relation_kind", Values: values})
	}
	return nil
}

var faviconIconSQL = `
SELECT DISTINCT ON (favicon_mmh3) favicon_mmh3,
       COALESCE(NULLIF(favicon_url,''), substring(url from '^(https?://[^/]+)') || '/favicon.ico') AS icon_url,
       last_seen
FROM assets
WHERE favicon_mmh3 <> ''
  AND NOT ` + assetArchivedPredicateSQL("assets") + `
  AND (favicon_url <> '' OR url ~ '^https?://')
  AND COALESCE(quality,'ok') = 'ok'
  AND ($1 = '' OR type = $1)
  AND ($2 = 0 OR company_id = $2)
  AND (NOT $3::boolean OR company_id IS NULL)
ORDER BY favicon_mmh3, last_seen DESC`

// attachFaviconIcons fills the icon dimension with one recent URL per hash.
// The facet query only counts values; the hash alone cannot be rendered.
func (s *AssetStore) attachFaviconIcons(facets *AssetFacets, typ string, companyID int64, unassigned bool) error {
	var target *AssetFacetGroup
	for i := range facets.Groups {
		if facets.Groups[i].Key == "favicon" {
			target = &facets.Groups[i]
			break
		}
	}
	if target == nil {
		return nil
	}
	rows, err := s.db.Query(faviconIconSQL, typ, companyID, unassigned)
	if err != nil {
		return err
	}
	defer rows.Close()
	icons := map[string]string{}
	for rows.Next() {
		var hash, url string
		var lastSeen time.Time
		if err := rows.Scan(&hash, &url, &lastSeen); err != nil {
			return err
		}
		icons[hash] = url
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range target.Values {
		target.Values[i].Icon = icons[target.Values[i].Value]
	}
	return nil
}
