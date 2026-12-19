package db

import (
	"fmt"
	"strings"
)

// AssetListQueryParams is the raw external-asset read-query surface shared by
// the HTTP handlers (/api/assets, /api/assets/export) and the agent
// list_assets tool. Empty strings and nil pointers mean "not filtered"; every
// value is validated against the same whitelist so the page and the agent
// cannot drift apart.
type AssetListQueryParams struct {
	Sort         string
	Order        string
	PriorityBand string
	Scored       *bool
	Freshness    string
	Tag          string
	RelationKind string
	HasRelation  *bool
}

// NormalizedAssetListQuery is the validated form of AssetListQueryParams.
// The zero filter keeps the default archive exclusion (Archived nil).
type NormalizedAssetListQuery struct {
	Sort   AssetSort
	Filter AssetListFilter
}

// NormalizeAssetListQuery validates the orthogonal external list filters and
// the sort order. Error values are stable codes reused in HTTP 400 responses
// and agent tool errors.
func NormalizeAssetListQuery(p AssetListQueryParams) (NormalizedAssetListQuery, error) {
	sort, err := ParseAssetSort(p.Sort, p.Order)
	if err != nil {
		return NormalizedAssetListQuery{}, err
	}
	priorityBand := strings.ToLower(strings.TrimSpace(p.PriorityBand))
	if priorityBand != "" && !ValidAssetPriorityBand(priorityBand) {
		return NormalizedAssetListQuery{}, fmt.Errorf("invalid_priority_band")
	}
	tag, err := ValidateAssetTagFilter(p.Tag)
	if err != nil {
		return NormalizedAssetListQuery{}, err
	}
	freshness, err := ParseAssetFreshness(p.Freshness)
	if err != nil {
		return NormalizedAssetListQuery{}, err
	}
	relationKind := strings.TrimSpace(p.RelationKind)
	if relationKind != "" && !ValidAssetRelationKind(relationKind) {
		return NormalizedAssetListQuery{}, fmt.Errorf("invalid_relation_kind")
	}
	return NormalizedAssetListQuery{
		Sort: sort,
		Filter: AssetListFilter{
			PriorityBand: priorityBand,
			Scored:       p.Scored,
			Tag:          tag,
			Freshness:    freshness,
			RelationKind: relationKind,
			HasRelation:  p.HasRelation,
		},
	}, nil
}

// AssetPlaneQueryParams is the raw intranet / cloud read-query surface shared
// by GET /api/asset-planes/{plane}/items, its export handler and the agent
// search_asset_plane tool.
type AssetPlaneQueryParams struct {
	Sort         string
	Order        string
	Freshness    string
	Tag          string
	RelationKind string
	HasRelation  *bool
}

// NormalizedAssetPlaneQuery is the validated form of AssetPlaneQueryParams.
type NormalizedAssetPlaneQuery struct {
	Sort         string
	Order        string
	Freshness    string
	Tag          string
	RelationKind string
	HasRelation  *bool
}

// NormalizeAssetPlaneQuery validates the shared intranet / cloud filters and
// sort order. It returns the same stable error codes as the HTTP handlers.
func NormalizeAssetPlaneQuery(p AssetPlaneQueryParams) (NormalizedAssetPlaneQuery, error) {
	sortKey, orderDir, err := NormalizeAssetPlaneSort(p.Sort, p.Order)
	if err != nil {
		return NormalizedAssetPlaneQuery{}, err
	}
	tag, err := ValidateAssetTagFilter(p.Tag)
	if err != nil {
		return NormalizedAssetPlaneQuery{}, fmt.Errorf("invalid_tag")
	}
	freshness, err := ParseAssetFreshness(p.Freshness)
	if err != nil {
		return NormalizedAssetPlaneQuery{}, fmt.Errorf("invalid_freshness")
	}
	relationKind := strings.TrimSpace(p.RelationKind)
	if relationKind != "" && !ValidAssetRelationKind(relationKind) {
		return NormalizedAssetPlaneQuery{}, fmt.Errorf("invalid_relation_kind")
	}
	return NormalizedAssetPlaneQuery{
		Sort:         sortKey,
		Order:        orderDir,
		Freshness:    freshness,
		Tag:          tag,
		RelationKind: relationKind,
		HasRelation:  p.HasRelation,
	}, nil
}
