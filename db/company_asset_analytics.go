package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CompanyAssetAnalytics is the company-level view of asset growth, source
// composition and collection coverage. All counts exclude archived and merged
// refs. Growth dates and the response timezone are explicitly UTC.
type CompanyAssetAnalytics struct {
	CompanyID int64                   `json:"company_id"`
	Days      int                     `json:"days"`
	Timezone  string                  `json:"timezone"`
	Growth    CompanyAssetGrowth      `json:"growth"`
	SourceMix CompanyAssetSourceMix   `json:"source_mix"`
	Coverage  CompanyAssetCoverageSet `json:"coverage"`
}

type CompanyAssetGrowth struct {
	ByDay  []CompanyAssetGrowthDay `json:"by_day"`
	Totals CompanyAssetPlaneCounts `json:"totals"`
}

type CompanyAssetGrowthDay struct {
	Date     string `json:"date"`
	External int    `json:"external"`
	Intranet int    `json:"intranet"`
	Cloud    int    `json:"cloud"`
	Total    int    `json:"total"`
}

type CompanyAssetPlaneCounts struct {
	External int `json:"external"`
	Intranet int `json:"intranet"`
	Cloud    int `json:"cloud"`
	Total    int `json:"total"`
}

type CompanyAssetSourceMix struct {
	External CompanyAssetPlaneSourceMix `json:"external"`
	Intranet CompanyAssetPlaneSourceMix `json:"intranet"`
	Cloud    CompanyAssetPlaneSourceMix `json:"cloud"`
}

type CompanyAssetPlaneSourceMix struct {
	SourceTable string                   `json:"source_table"`
	Items       []CompanyAssetSourceItem `json:"items"`
}

type CompanyAssetSourceItem struct {
	SourceKind string `json:"source_kind"`
	Count      int    `json:"count"`
}

type CompanyAssetCoverageSet struct {
	External CompanyAssetCoverage `json:"external"`
	Intranet CompanyAssetCoverage `json:"intranet"`
	Cloud    CompanyAssetCoverage `json:"cloud"`
}

type CompanyAssetCoverage struct {
	Total                 int        `json:"total"`
	GapCount              int        `json:"gap_count"`
	GapRatio              *float64   `json:"gap_ratio"`
	GapBasis              string     `json:"gap_basis"`
	ScreenshotCovered     *int       `json:"screenshot_covered,omitempty"`
	ScreenshotTotal       *int       `json:"screenshot_total,omitempty"`
	ScreenshotRatio       *float64   `json:"screenshot_ratio,omitempty"`
	HTTPCovered           *int       `json:"http_covered,omitempty"`
	HTTPRatio             *float64   `json:"http_ratio,omitempty"`
	TLSCovered            *int       `json:"tls_covered,omitempty"`
	TLSRatio              *float64   `json:"tls_ratio,omitempty"`
	LastObservedAt        *time.Time `json:"last_observed_at,omitempty"`
	ObservationTimeSource string     `json:"observation_time_source"`
}

func validCompanyAssetAnalyticsDays(days int) bool {
	return days == 7 || days == 30 || days == 90
}

func ratioOrNil(part, total int) *float64 {
	if total <= 0 {
		return nil
	}
	value := float64(part) / float64(total)
	return &value
}

// CompanyAssetAnalytics returns the three company analytics blocks. The caller
// is responsible for checking that the company exists.
func (s *AssetStore) CompanyAssetAnalytics(companyID int64, days int) (*CompanyAssetAnalytics, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("invalid company id")
	}
	if !validCompanyAssetAnalyticsDays(days) {
		return nil, fmt.Errorf("invalid analytics days")
	}
	out := &CompanyAssetAnalytics{
		CompanyID: companyID,
		Days:      days,
		Timezone:  "UTC",
		Growth: CompanyAssetGrowth{
			ByDay: []CompanyAssetGrowthDay{},
		},
		SourceMix: CompanyAssetSourceMix{
			External: CompanyAssetPlaneSourceMix{SourceTable: "asset_provenance", Items: []CompanyAssetSourceItem{}},
			Intranet: CompanyAssetPlaneSourceMix{SourceTable: "asset_observations", Items: []CompanyAssetSourceItem{}},
			Cloud:    CompanyAssetPlaneSourceMix{SourceTable: "asset_observations", Items: []CompanyAssetSourceItem{}},
		},
		Coverage: CompanyAssetCoverageSet{
			External: CompanyAssetCoverage{GapBasis: "quality_suspicious", ObservationTimeSource: "asset_provenance.retrieved_at"},
			Intranet: CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
			Cloud:    CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
		},
	}
	if err := s.fillCompanyAssetGrowth(out); err != nil {
		return nil, err
	}
	externalMix, err := s.companyAssetSourceMix(companyID, AssetPlaneExternal, "asset_provenance")
	if err != nil {
		return nil, err
	}
	intranetMix, err := s.companyAssetSourceMix(companyID, AssetPlaneIntranet, "asset_observations")
	if err != nil {
		return nil, err
	}
	cloudMix, err := s.companyAssetSourceMix(companyID, AssetPlaneCloud, "asset_observations")
	if err != nil {
		return nil, err
	}
	out.SourceMix.External.Items = externalMix
	out.SourceMix.Intranet.Items = intranetMix
	out.SourceMix.Cloud.Items = cloudMix

	externalCoverage, err := s.companyExternalCoverage(companyID)
	if err != nil {
		return nil, err
	}
	out.Coverage.External = externalCoverage
	intranetCoverage, err := s.companyPlaneCoverage(companyID, AssetPlaneIntranet)
	if err != nil {
		return nil, err
	}
	out.Coverage.Intranet = intranetCoverage
	cloudCoverage, err := s.companyPlaneCoverage(companyID, AssetPlaneCloud)
	if err != nil {
		return nil, err
	}
	out.Coverage.Cloud = cloudCoverage
	return out, nil
}

func (s *AssetStore) fillCompanyAssetGrowth(out *CompanyAssetAnalytics) error {
	rows, err := s.db.Query(`
SELECT to_char((r.first_seen AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS day,
       r.plane,
       count(*)
FROM asset_refs r
JOIN asset_owner_scopes s
  ON s.id = r.owner_scope_id AND s.kind = 'company' AND s.company_id = $1
WHERE r.archived_at IS NULL
  AND r.merged_into_ref_id IS NULL
  AND r.first_seen IS NOT NULL
  AND r.first_seen >= ((date_trunc('day', now() AT TIME ZONE 'UTC') - ($2::int - 1) * interval '1 day') AT TIME ZONE 'UTC')
GROUP BY 1, r.plane
ORDER BY 1, r.plane`, out.CompanyID, out.Days)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := map[string]int{}
	for rows.Next() {
		var day, plane string
		var count int
		if err := rows.Scan(&day, &plane, &count); err != nil {
			return err
		}
		at, ok := index[day]
		if !ok {
			at = len(out.Growth.ByDay)
			index[day] = at
			out.Growth.ByDay = append(out.Growth.ByDay, CompanyAssetGrowthDay{Date: day})
		}
		entry := &out.Growth.ByDay[at]
		switch plane {
		case AssetPlaneExternal:
			entry.External += count
			out.Growth.Totals.External += count
		case AssetPlaneIntranet:
			entry.Intranet += count
			out.Growth.Totals.Intranet += count
		case AssetPlaneCloud:
			entry.Cloud += count
			out.Growth.Totals.Cloud += count
		}
		entry.Total += count
		out.Growth.Totals.Total += count
	}
	return rows.Err()
}

func (s *AssetStore) companyAssetSourceMix(companyID int64, plane, table string) ([]CompanyAssetSourceItem, error) {
	if plane == AssetPlaneExternal {
		return s.queryCompanySourceMix(`
SELECT ap.source_kind, count(DISTINCT ap.asset_id)
FROM asset_provenance ap
JOIN assets a ON a.id = ap.asset_id
WHERE a.company_id = $1
  AND ap.source_kind <> ''
  AND EXISTS (
      SELECT 1 FROM asset_refs r
      WHERE r.plane = 'external' AND r.local_id = a.id AND r.kind = a.type
        AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
  )
GROUP BY ap.source_kind
ORDER BY count(DISTINCT ap.asset_id) DESC, ap.source_kind ASC`, companyID)
	}
	if table != "asset_observations" {
		return nil, fmt.Errorf("invalid source mix plane %q", plane)
	}
	return s.queryCompanySourceMix(`
SELECT o.source_kind, count(DISTINCT o.asset_ref_id)
FROM asset_observations o
JOIN asset_refs r
  ON r.id = o.asset_ref_id AND r.owner_scope_id = o.owner_scope_id AND r.plane = $2
JOIN asset_owner_scopes s
  ON s.id = r.owner_scope_id AND s.kind = 'company' AND s.company_id = $1
WHERE r.archived_at IS NULL
  AND r.merged_into_ref_id IS NULL
  AND o.source_kind <> ''
GROUP BY o.source_kind
ORDER BY count(DISTINCT o.asset_ref_id) DESC, o.source_kind ASC`, companyID, plane)
}

func (s *AssetStore) queryCompanySourceMix(query string, args ...any) ([]CompanyAssetSourceItem, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CompanyAssetSourceItem{}
	for rows.Next() {
		var item CompanyAssetSourceItem
		if err := rows.Scan(&item.SourceKind, &item.Count); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *AssetStore) companyExternalCoverage(companyID int64) (CompanyAssetCoverage, error) {
	out := CompanyAssetCoverage{
		GapBasis:              "quality_suspicious",
		ObservationTimeSource: "asset_provenance.retrieved_at",
	}
	var screenshot, httpCovered, tlsCovered int
	var lastObserved sql.NullTime
	err := s.db.QueryRow(`
WITH live AS (
    SELECT a.id, a.quality, a.screenshot_artifact_id
    FROM assets a
    WHERE a.company_id = $1
      AND EXISTS (
          SELECT 1 FROM asset_refs r
          WHERE r.plane = 'external' AND r.local_id = a.id AND r.kind = a.type
            AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
      )
)
SELECT count(*),
       count(*) FILTER (WHERE COALESCE(quality, 'ok') = 'suspicious'),
       count(*) FILTER (WHERE screenshot_artifact_id IS NOT NULL),
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM asset_http_details h WHERE h.asset_id = live.id)),
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM asset_certificates c WHERE c.asset_id = live.id)),
       (SELECT MAX(ap.retrieved_at) FROM asset_provenance ap WHERE ap.asset_id IN (SELECT id FROM live))
FROM live`, companyID).Scan(&out.Total, &out.GapCount, &screenshot, &httpCovered, &tlsCovered, &lastObserved)
	if err != nil {
		return out, err
	}
	out.GapRatio = ratioOrNil(out.GapCount, out.Total)
	out.ScreenshotCovered = &screenshot
	out.ScreenshotTotal = &out.Total
	out.ScreenshotRatio = ratioOrNil(screenshot, out.Total)
	out.HTTPCovered = &httpCovered
	out.HTTPRatio = ratioOrNil(httpCovered, out.Total)
	out.TLSCovered = &tlsCovered
	out.TLSRatio = ratioOrNil(tlsCovered, out.Total)
	if lastObserved.Valid {
		value := lastObserved.Time
		out.LastObservedAt = &value
	}
	return out, nil
}

func (s *AssetStore) companyPlaneCoverage(companyID int64, plane string) (CompanyAssetCoverage, error) {
	out := CompanyAssetCoverage{
		GapBasis:              "has_missing",
		ObservationTimeSource: "asset_observations.last_seen",
	}
	store := s.db.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if errors.Is(err, ErrAssetOwnerScopeNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	overview, err := store.Overview(plane, scope)
	if err != nil {
		return out, err
	}
	out.Total = overview.Counts["total"]
	out.GapCount = overview.MissingCount
	out.GapRatio = ratioOrNil(out.GapCount, out.Total)

	if plane == AssetPlaneIntranet {
		apps := overview.Counts["app"]
		var covered int
		if err := s.db.QueryRow(`
SELECT count(*)
FROM intranet_apps a
JOIN asset_refs r ON r.id = a.ref_id
WHERE r.owner_scope_id = $1 AND r.plane = 'intranet'
  AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
  AND a.status <> 'deleted' AND a.screenshot_artifact_id IS NOT NULL`, scope.ID).Scan(&covered); err != nil {
			return out, err
		}
		out.ScreenshotCovered = &covered
		out.ScreenshotTotal = &apps
		out.ScreenshotRatio = ratioOrNil(covered, apps)
	}

	var lastObserved sql.NullTime
	if err := s.db.QueryRow(`
SELECT MAX(o.last_seen)
FROM asset_observations o
JOIN asset_refs r
  ON r.id = o.asset_ref_id AND r.owner_scope_id = o.owner_scope_id AND r.plane = $2
WHERE r.owner_scope_id = $1 AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL`,
		scope.ID, plane).Scan(&lastObserved); err != nil {
		return out, err
	}
	if lastObserved.Valid {
		value := lastObserved.Time
		out.LastObservedAt = &value
	}
	return out, nil
}
