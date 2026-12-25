package db

import "testing"

func TestParseAssetSort(t *testing.T) {
	cases := []struct {
		sort    string
		order   string
		field   AssetSortField
		desc    bool
		wantErr string
	}{
		{"", "", AssetSortLastSeen, true, ""},
		{"last_seen", "desc", AssetSortLastSeen, true, ""},
		{"created_at", "", AssetSortCreatedAt, true, ""},
		{"updated_at", "asc", AssetSortUpdatedAt, false, ""},
		{"priority", "", AssetSortPriority, true, ""},
		{"priority", "desc", AssetSortPriority, true, ""},
		{"priority", "asc", "", true, "invalid_order"},
		{"name", "", "", true, "invalid_sort"},
		{"last_seen", "sideways", "", true, "invalid_order"},
	}
	for _, tc := range cases {
		got, err := ParseAssetSort(tc.sort, tc.order)
		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("ParseAssetSort(%q,%q) error = %v, want %q", tc.sort, tc.order, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseAssetSort(%q,%q) unexpected error: %v", tc.sort, tc.order, err)
		}
		if got.Field != tc.field || got.Desc != tc.desc {
			t.Fatalf("ParseAssetSort(%q,%q) = %+v, want field=%s desc=%v", tc.sort, tc.order, got, tc.field, tc.desc)
		}
	}
}

func TestAssetSortOrderByClause(t *testing.T) {
	cases := []struct {
		sort AssetSort
		want string
	}{
		{AssetSort{Field: AssetSortLastSeen, Desc: true}, "last_seen DESC, id DESC"},
		{AssetSort{Field: AssetSortLastSeen, Desc: false}, "last_seen ASC NULLS FIRST, id ASC"},
		{AssetSort{Field: AssetSortCreatedAt, Desc: true}, "created_at DESC, id DESC"},
		{AssetSort{Field: AssetSortUpdatedAt, Desc: false}, "updated_at ASC, id ASC"},
		{AssetSort{Field: AssetSortPriority, Desc: true}, `(pri.effective_score IS NULL) ASC, pri.effective_score DESC NULLS LAST, CASE WHEN pri.score_basis='risk_backed' THEN 0 ELSE 1 END ASC, (CASE WHEN pri.evidence_updated_at IS NULL OR pri.evidence_updated_at < now() - interval '30 days' THEN 'stale' ELSE pri.score_status END = 'stale') ASC, pri.scored_at DESC, pri.score_id DESC, assets.id DESC`},
	}
	for _, tc := range cases {
		if got := tc.sort.orderByClause(); got != tc.want {
			t.Fatalf("orderByClause() = %q, want %q", got, tc.want)
		}
	}
}

func TestNormalizeAssetPlaneSort(t *testing.T) {
	cases := []struct {
		sort, order string
		wantSort    string
		wantOrder   string
		wantErr     string
	}{
		{"", "", "last_seen", "desc", ""},
		{"last_seen", "", "last_seen", "desc", ""},
		{"name", "", "name", "asc", ""},
		{"name", "desc", "name", "desc", ""},
		{"missing", "", "missing", "desc", ""},
		{"created_at", "", "", "", "invalid_sort"},
		{"last_seen", "sideways", "", "", "invalid_order"},
	}
	for _, tc := range cases {
		gotSort, gotOrder, err := NormalizeAssetPlaneSort(tc.sort, tc.order)
		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("NormalizeAssetPlaneSort(%q,%q) error = %v, want %q", tc.sort, tc.order, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizeAssetPlaneSort(%q,%q) unexpected error: %v", tc.sort, tc.order, err)
		}
		if gotSort != tc.wantSort || gotOrder != tc.wantOrder {
			t.Fatalf("NormalizeAssetPlaneSort(%q,%q) = (%q,%q), want (%q,%q)", tc.sort, tc.order, gotSort, gotOrder, tc.wantSort, tc.wantOrder)
		}
	}
}

func TestAssetPlaneOrderClause(t *testing.T) {
	cases := []struct {
		sort, order string
		want        string
	}{
		{"last_seen", "desc", "q.last_seen DESC NULLS LAST, q.name ASC, q.ref_id DESC"},
		{"last_seen", "asc", "q.last_seen ASC NULLS FIRST, q.name ASC, q.ref_id DESC"},
		{"name", "asc", "lower(q.name) ASC NULLS LAST, q.ref_id DESC"},
		{"name", "desc", "lower(q.name) DESC NULLS LAST, q.ref_id DESC"},
		{"missing", "desc", "q.has_missing DESC, q.last_seen DESC NULLS LAST, q.ref_id DESC"},
		{"missing", "asc", "q.has_missing DESC, q.last_seen ASC NULLS FIRST, q.ref_id DESC"},
	}
	for _, tc := range cases {
		if got := assetPlaneOrderClause(tc.sort, tc.order); got != tc.want {
			t.Fatalf("assetPlaneOrderClause(%q,%q) = %q, want %q", tc.sort, tc.order, got, tc.want)
		}
	}
}

func TestEscapeAssetPlaneLike(t *testing.T) {
	if got := escapeAssetPlaneLike(`a%b_c\d`); got != `a\%b\_c\\d` {
		t.Fatalf("escapeAssetPlaneLike() = %q", got)
	}
}

func TestLimitAssetPlaneQueryRunes(t *testing.T) {
	if got := limitAssetPlaneQueryRunes("资产扫描", 3); got != "资产扫" {
		t.Fatalf("limitAssetPlaneQueryRunes() = %q", got)
	}
	if got := limitAssetPlaneQueryRunes("abc", 10); got != "abc" {
		t.Fatalf("limitAssetPlaneQueryRunes() = %q", got)
	}
}
