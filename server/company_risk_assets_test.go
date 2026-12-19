package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCompanyRiskAssetsHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	marker := fmt.Sprintf("company-risk-%d", time.Now().UnixNano())
	store := m.pg.Assets()

	companyID, _, err := m.pg.Companies().UpsertCompany(marker, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })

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
			ModelVersion: "test-company-risk", ProfileModelVersion: "test-profile",
			EvidenceUpdatedAt: &now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	criticalID := createAsset("critical")
	lowID := createAsset("low")
	unscoredID := createAsset("unscored")
	scoreAsset(criticalID, 95, "critical")
	scoreAsset(lowID, 20, "low")

	// Intranet host with missing fields for the same company scope.
	ps := m.pg.AssetPlanes()
	scope, err := ps.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var hostRef int64
	if err := m.pg.QueryRow(`INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
		VALUES ($1,'intranet','host',$2,$2) RETURNING id`, scope.ID, marker+"-host").Scan(&hostRef); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, hostRef); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, fqdn, join_state, missing_fields)
		VALUES ($1,$2,$3,'host-1','host1.corp.test','unknown',$4::text[])`,
		hostRef, scope.ID, marker+"-host", `{os,fqdn}`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM asset_refs WHERE id=$1`, hostRef) })

	call := func(id int64, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/companies/"+strconv.FormatInt(id, 10)+"/risk-assets"+query, nil)
		req.SetPathValue("id", strconv.FormatInt(id, 10))
		rec := httptest.NewRecorder()
		s.companyRiskAssets(rec, req)
		return rec
	}

	rec := call(companyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("risk assets status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		CompanyID int64 `json:"company_id"`
		External  struct {
			Scored      bool           `json:"scored"`
			Total       int            `json:"total"`
			TotalScored int            `json:"total_scored"`
			Bands       map[string]int `json:"bands"`
			Top         []struct {
				AssetID       int64    `json:"asset_id"`
				Name          string   `json:"name"`
				Type          string   `json:"type"`
				PriorityScore *float64 `json:"priority_score"`
				PriorityBand  string   `json:"priority_band"`
				EntryKind     string   `json:"entry_kind"`
				ScoreStatus   string   `json:"score_status"`
				ScoredAt      *string  `json:"scored_at"`
			} `json:"top"`
		} `json:"external"`
		Intranet struct {
			Scored  bool `json:"scored"`
			TopGaps []struct {
				RefID         int64    `json:"ref_id"`
				Name          string   `json:"name"`
				Kind          string   `json:"kind"`
				MissingFields []string `json:"missing_fields"`
			} `json:"top_gaps"`
		} `json:"intranet"`
		Cloud struct {
			Scored  bool              `json:"scored"`
			TopGaps []json.RawMessage `json:"top_gaps"`
		} `json:"cloud"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.CompanyID != companyID {
		t.Fatalf("company_id = %d, want %d", body.CompanyID, companyID)
	}
	ext := body.External
	if !ext.Scored || ext.Total != 3 || ext.TotalScored != 2 {
		t.Fatalf("external scored/total/total_scored = %v/%d/%d, want true/3/2", ext.Scored, ext.Total, ext.TotalScored)
	}
	if ext.Bands["critical"] != 1 || ext.Bands["low"] != 1 || ext.Bands["unscored"] != 1 {
		t.Fatalf("external bands = %v", ext.Bands)
	}
	if len(ext.Top) != 2 {
		t.Fatalf("external top = %+v, want 2 scored assets (unscored excluded)", ext.Top)
	}
	if ext.Top[0].AssetID != criticalID || ext.Top[1].AssetID != lowID {
		t.Fatalf("external top order = [%d %d], want [%d %d]", ext.Top[0].AssetID, ext.Top[1].AssetID, criticalID, lowID)
	}
	if ext.Top[0].PriorityBand != "critical" || ext.Top[0].EntryKind != "asset" || ext.Top[0].ScoreStatus != "current" {
		t.Fatalf("top[0] = %+v", ext.Top[0])
	}
	if ext.Top[0].PriorityScore == nil || *ext.Top[0].PriorityScore != 95 {
		t.Fatalf("top[0] priority score = %v, want 95", ext.Top[0].PriorityScore)
	}
	if !strings.Contains(ext.Top[0].Name, "-critical.example.test") || ext.Top[0].Type != "subdomain" {
		t.Fatalf("top[0] name/type = %q/%q", ext.Top[0].Name, ext.Top[0].Type)
	}
	if ext.Top[0].ScoredAt == nil {
		t.Fatal("top[0] scored_at missing")
	}
	for _, item := range ext.Top {
		if item.AssetID == unscoredID {
			t.Fatalf("unscored asset leaked into external top: %+v", ext.Top)
		}
	}

	if body.Intranet.Scored {
		t.Fatal("intranet.scored = true, want false (the plane has no risk score)")
	}
	if len(body.Intranet.TopGaps) != 1 {
		t.Fatalf("intranet.top_gaps = %+v, want 1 host", body.Intranet.TopGaps)
	}
	gap := body.Intranet.TopGaps[0]
	if gap.RefID != hostRef || gap.Kind != "host" || gap.Name != "host1.corp.test" {
		t.Fatalf("intranet gap = %+v", gap)
	}
	if len(gap.MissingFields) != 2 || gap.MissingFields[0] != "os" || gap.MissingFields[1] != "fqdn" {
		t.Fatalf("intranet gap missing_fields = %v, want [os fqdn]", gap.MissingFields)
	}
	if body.Cloud.Scored || len(body.Cloud.TopGaps) != 0 {
		t.Fatalf("cloud = scored %v gaps %d, want false/0", body.Cloud.Scored, len(body.Cloud.TopGaps))
	}
	if strings.Contains(rec.Body.String(), `"top_gaps":null`) || strings.Contains(rec.Body.String(), `"top":null`) {
		t.Fatalf("empty lists must be [] not null: %s", rec.Body.String())
	}

	// A company without any scores reports scored=false and empty top.
	emptyID, _, err := m.pg.Companies().UpsertCompany(marker+"-empty", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(emptyID, true) })
	rec = call(emptyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty company status=%d body=%s", rec.Code, rec.Body.String())
	}
	var empty struct {
		External struct {
			Scored      bool              `json:"scored"`
			Total       int               `json:"total"`
			TotalScored int               `json:"total_scored"`
			Top         []json.RawMessage `json:"top"`
		} `json:"external"`
		Intranet struct {
			TopGaps []json.RawMessage `json:"top_gaps"`
		} `json:"intranet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.External.Scored || empty.External.Total != 0 || empty.External.TotalScored != 0 || len(empty.External.Top) != 0 {
		t.Fatalf("empty company external = %+v", empty.External)
	}
	if empty.External.Top == nil || empty.Intranet.TopGaps == nil {
		t.Fatalf("empty company lists must be [] not null: %s", rec.Body.String())
	}

	// Missing company -> 404; invalid limit -> 400.
	if rec := call(900000000000000+time.Now().UnixNano()%1000000, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown company status=%d body=%s, want 404", rec.Code, rec.Body.String())
	}
	for _, query := range []string{"?limit=abc", "?limit=0", "?limit=-3"} {
		if rec := call(companyID, query); rec.Code != http.StatusBadRequest {
			t.Fatalf("limit query %q status=%d body=%s, want 400", query, rec.Code, rec.Body.String())
		}
	}
	if rec := call(companyID, "?limit=500"); rec.Code != http.StatusOK {
		t.Fatalf("limit=500 status=%d body=%s, want clamped 200", rec.Code, rec.Body.String())
	}
}
