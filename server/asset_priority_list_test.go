package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestParseAssetListQueryPriorityParams(t *testing.T) {
	tests := []struct {
		name      string
		query     url.Values
		wantField db.AssetSortField
		wantDesc  bool
		wantBand  string
		wantScore *bool
		wantErr   string
	}{
		{name: "default", query: url.Values{}, wantField: db.AssetSortLastSeen, wantDesc: true},
		{name: "priority desc", query: url.Values{"sort": {"priority"}, "order": {"desc"}}, wantField: db.AssetSortPriority, wantDesc: true},
		{name: "priority default order", query: url.Values{"sort": {"priority"}}, wantField: db.AssetSortPriority, wantDesc: true},
		{name: "priority asc rejected", query: url.Values{"sort": {"priority"}, "order": {"asc"}}, wantErr: "invalid_order"},
		{name: "unknown sort", query: url.Values{"sort": {"priority_score"}}, wantErr: "invalid_sort"},
		{name: "band lowercase", query: url.Values{"priority_band": {" HIGH "}}, wantField: db.AssetSortLastSeen, wantDesc: true, wantBand: "high"},
		{name: "band invalid", query: url.Values{"priority_band": {"urgent"}}, wantErr: "invalid_priority_band"},
		{name: "scored true", query: url.Values{"scored": {"true"}}, wantField: db.AssetSortLastSeen, wantDesc: true, wantScore: boolPtrValue(true)},
		{name: "scored false", query: url.Values{"scored": {"false"}}, wantField: db.AssetSortLastSeen, wantDesc: true, wantScore: boolPtrValue(false)},
		{name: "scored invalid", query: url.Values{"scored": {"yes"}}, wantErr: "invalid_scored"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseAssetListQuery(tt.query)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.sort.Field != tt.wantField || got.sort.Desc != tt.wantDesc {
				t.Fatalf("sort = %+v, want %s desc=%v", got.sort, tt.wantField, tt.wantDesc)
			}
			if got.priorityBand != tt.wantBand {
				t.Fatalf("priorityBand = %q, want %q", got.priorityBand, tt.wantBand)
			}
			switch {
			case tt.wantScore == nil && got.scored != nil:
				t.Fatalf("scored = %v, want nil", *got.scored)
			case tt.wantScore != nil && (got.scored == nil || *got.scored != *tt.wantScore):
				t.Fatalf("scored = %v, want %v", got.scored, *tt.wantScore)
			}
		})
	}
}

func boolPtrValue(v bool) *bool { return &v }

func TestAssetListPrioritySortFilterAndBandsHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	marker := fmt.Sprintf("asset-priority-http-%d", time.Now().UnixNano())
	store := m.pg.Assets()

	var companyID int64
	if err := m.pg.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })

	createAsset := func(suffix string) int64 {
		t.Helper()
		var id int64
		domain := marker + "-" + suffix + ".example.test"
		if err := m.pg.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
			domain, companyID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM assets WHERE id=$1`, id) })
		return id
	}
	scoreAsset := func(assetID int64, value float64, band string) {
		t.Helper()
		now := time.Now().UTC()
		if _, err := store.UpsertAssetEntryScore(db.AssetEntryScoreInput{
			AssetID: assetID, EntryKind: "asset", EntryKey: "self",
			PriorityScore: &value, PriorityBand: band, Confidence: &value,
			ProfileCompleteness: &value, ProfileStatus: "incomplete", ScoreStatus: "current",
			Components: map[string]any{}, Reasons: []map[string]any{}, MissingData: []string{},
			ModelVersion: "test-priority-http", ProfileModelVersion: "test-profile",
			EvidenceUpdatedAt: &now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	low := createAsset("low")
	critical := createAsset("critical")
	unscored := createAsset("unscored")
	scoreAsset(low, 20, "low")
	scoreAsset(critical, 95, "critical")

	list := func(query string) []int64 {
		t.Helper()
		rec := httptest.NewRecorder()
		s.listAssets(rec, httptest.NewRequest(http.MethodGet, "/api/assets?"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("list %s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		var body struct {
			Total  int `json:"total"`
			Assets []struct {
				ID int64 `json:"id"`
			} `json:"assets"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Total != len(body.Assets) {
			t.Fatalf("list %s total=%d, assets=%d", query, body.Total, len(body.Assets))
		}
		out := make([]int64, 0, len(body.Assets))
		for _, item := range body.Assets {
			out = append(out, item.ID)
		}
		return out
	}

	base := fmt.Sprintf("type=subdomain&company_id=%d", companyID)
	got := list(base + "&sort=priority")
	want := []int64{critical, low, unscored}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("sort=priority = %v, want %v", got, want)
		}
	}
	if got := list(base + "&priority_band=critical"); len(got) != 1 || got[0] != critical {
		t.Fatalf("priority_band=critical = %v, want [%d]", got, critical)
	}
	if got := list(base + "&scored=false"); len(got) != 1 || got[0] != unscored {
		t.Fatalf("scored=false = %v, want [%d]", got, unscored)
	}

	for _, query := range []string{
		base + "&sort=priority&order=asc",
		base + "&priority_band=urgent",
		base + "&scored=maybe",
	} {
		rec := httptest.NewRecorder()
		s.listAssets(rec, httptest.NewRequest(http.MethodGet, "/api/assets?"+query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("list %s status=%d body=%s, want 400", query, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	s.assetFacets(rec, httptest.NewRequest(http.MethodGet, "/api/assets/facets?type=subdomain&company_id="+fmt.Sprint(companyID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("facets status=%d body=%s", rec.Code, rec.Body.String())
	}
	var facets struct {
		PriorityBands *db.AssetPriorityBandCounts `json:"priority_bands"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &facets); err != nil {
		t.Fatal(err)
	}
	if facets.PriorityBands == nil {
		t.Fatalf("facets response=%s, want priority_bands", rec.Body.String())
	}
	if facets.PriorityBands.Total != 3 || facets.PriorityBands.Scored != 2 ||
		facets.PriorityBands.Bands.Critical != 1 || facets.PriorityBands.Bands.Low != 1 ||
		facets.PriorityBands.Bands.Unscored != 1 {
		t.Fatalf("priority_bands = %+v", facets.PriorityBands)
	}
}
