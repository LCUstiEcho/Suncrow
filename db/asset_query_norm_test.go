package db

import (
	"strings"
	"testing"
)

func TestNormalizeAssetListQueryWhitelist(t *testing.T) {
	base, err := NormalizeAssetListQuery(AssetListQueryParams{})
	if err != nil {
		t.Fatalf("empty params must be valid: %v", err)
	}
	if base.Sort != (AssetSort{Field: AssetSortLastSeen, Desc: true}) {
		t.Fatalf("default sort = %+v, want last_seen desc", base.Sort)
	}
	if base.Filter != (AssetListFilter{}) {
		t.Fatalf("default filter = %+v, want zero filter (archived excluded by default)", base.Filter)
	}

	scored := true
	full, err := NormalizeAssetListQuery(AssetListQueryParams{
		Sort: "priority", Order: "desc", PriorityBand: " HIGH ", Scored: &scored,
		Freshness: " ACTIVE ", Tag: " prod ", RelationKind: "member_of",
	})
	if err != nil {
		t.Fatalf("valid params rejected: %v", err)
	}
	if full.Sort != (AssetSort{Field: AssetSortPriority, Desc: true}) {
		t.Fatalf("sort = %+v", full.Sort)
	}
	if full.Filter.PriorityBand != "high" || full.Filter.Freshness != "active" ||
		full.Filter.Tag != "prod" || full.Filter.RelationKind != "member_of" ||
		full.Filter.Scored == nil || !*full.Filter.Scored {
		t.Fatalf("normalized filter = %+v", full.Filter)
	}

	cases := []struct {
		name string
		in   AssetListQueryParams
		want string
	}{
		{"priority asc rejected", AssetListQueryParams{Sort: "priority", Order: "asc"}, "invalid_order"},
		{"unknown sort", AssetListQueryParams{Sort: "score"}, "invalid_sort"},
		{"unknown order", AssetListQueryParams{Order: "sideways"}, "invalid_order"},
		{"unknown band", AssetListQueryParams{PriorityBand: "urgent"}, "invalid_priority_band"},
		{"unknown freshness", AssetListQueryParams{Freshness: "ancient"}, "invalid_freshness"},
		{"unknown relation kind", AssetListQueryParams{RelationKind: "secret_link"}, "invalid_relation_kind"},
		{"tag too long", AssetListQueryParams{Tag: strings.Repeat("t", AssetTagMaxRunes+1)}, "invalid_tag"},
	}
	for _, tc := range cases {
		_, err := NormalizeAssetListQuery(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %s", tc.name, err, tc.want)
		}
	}
}

func TestNormalizeAssetPlaneQueryWhitelist(t *testing.T) {
	base, err := NormalizeAssetPlaneQuery(AssetPlaneQueryParams{})
	if err != nil {
		t.Fatalf("empty params must be valid: %v", err)
	}
	if base.Sort == "" || base.Order == "" {
		t.Fatalf("default sort/order must be filled: %+v", base)
	}
	hasRelation := false
	full, err := NormalizeAssetPlaneQuery(AssetPlaneQueryParams{
		Sort: "name", Order: "asc", Freshness: "stale", Tag: " prod ",
		RelationKind: "trusts", HasRelation: &hasRelation,
	})
	if err != nil {
		t.Fatalf("valid params rejected: %v", err)
	}
	if full.Sort != "name" || full.Order != "asc" || full.Freshness != "stale" ||
		full.Tag != "prod" || full.RelationKind != "trusts" ||
		full.HasRelation == nil || *full.HasRelation {
		t.Fatalf("normalized plane query = %+v", full)
	}
	cases := []struct {
		name string
		in   AssetPlaneQueryParams
		want string
	}{
		{"unknown sort", AssetPlaneQueryParams{Sort: "score"}, "invalid_sort"},
		{"unknown order", AssetPlaneQueryParams{Sort: "last_seen", Order: "sideways"}, "invalid_order"},
		{"unknown freshness", AssetPlaneQueryParams{Freshness: "ancient"}, "invalid_freshness"},
		{"unknown relation kind", AssetPlaneQueryParams{RelationKind: "secret_link"}, "invalid_relation_kind"},
		{"tag too long", AssetPlaneQueryParams{Tag: strings.Repeat("t", AssetTagMaxRunes+1)}, "invalid_tag"},
	}
	for _, tc := range cases {
		_, err := NormalizeAssetPlaneQuery(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %s", tc.name, err, tc.want)
		}
	}
}
