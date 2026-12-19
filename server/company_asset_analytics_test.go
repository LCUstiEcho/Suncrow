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

func TestCompanyAssetAnalyticsHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}

	marker := fmt.Sprintf("company-analytics-%d", time.Now().UnixNano())
	companyID, _, err := m.pg.Companies().UpsertCompany(marker, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })

	var assetID int64
	if err := m.pg.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $1, $2, 'suspicious') RETURNING id`, "a."+marker+".test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO asset_provenance(asset_id, source_kind, source_ref) VALUES ($1,'fofa','fofa')`, assetID); err != nil {
		t.Fatal(err)
	}

	call := func(id int64, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/companies/"+strconv.FormatInt(id, 10)+"/asset-analytics"+query, nil)
		req.SetPathValue("id", strconv.FormatInt(id, 10))
		rec := httptest.NewRecorder()
		s.companyAssetAnalytics(rec, req)
		return rec
	}

	for _, tc := range []struct {
		query string
		days  int
	}{
		{"", 30},
		{"?days=7", 7},
		{"?days=30", 30},
		{"?days=90", 90},
	} {
		rec := call(companyID, tc.query)
		if rec.Code != http.StatusOK {
			t.Fatalf("query %q status=%d body=%s", tc.query, rec.Code, rec.Body.String())
		}
		var body db.CompanyAssetAnalytics
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.CompanyID != companyID || body.Days != tc.days || body.Timezone != "UTC" {
			t.Fatalf("query %q header = %+v", tc.query, body)
		}
		if body.Growth.ByDay == nil {
			t.Fatalf("query %q growth.by_day is null", tc.query)
		}
		if body.Growth.Totals.External != 1 || body.Growth.Totals.Total != 1 {
			t.Fatalf("query %q totals = %+v, want 1 external", tc.query, body.Growth.Totals)
		}
		if body.SourceMix.External.SourceTable != "asset_provenance" ||
			len(body.SourceMix.External.Items) != 1 || body.SourceMix.External.Items[0].SourceKind != "fofa" {
			t.Fatalf("query %q external source mix = %+v", tc.query, body.SourceMix.External)
		}
		if body.SourceMix.Intranet.SourceTable != "asset_observations" || body.SourceMix.Intranet.Items == nil {
			t.Fatalf("query %q intranet source mix = %+v", tc.query, body.SourceMix.Intranet)
		}
		if body.Coverage.External.Total != 1 || body.Coverage.External.GapCount != 1 ||
			body.Coverage.External.GapBasis != "quality_suspicious" {
			t.Fatalf("query %q external coverage = %+v", tc.query, body.Coverage.External)
		}
		if body.Coverage.Intranet.GapBasis != "has_missing" || body.Coverage.Cloud.GapBasis != "has_missing" {
			t.Fatalf("query %q plane coverage bases = %+v / %+v", tc.query, body.Coverage.Intranet, body.Coverage.Cloud)
		}
	}

	// Invalid days -> 400 invalid_days.
	for _, query := range []string{"?days=14", "?days=0", "?days=abc", "?days=-7"} {
		rec := call(companyID, query)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_days") {
			t.Fatalf("query %q status=%d body=%s, want 400 invalid_days", query, rec.Code, rec.Body.String())
		}
	}

	// Unknown company -> 404.
	rec := call(900000000000000+time.Now().UnixNano()%1000000, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown company status=%d body=%s, want 404", rec.Code, rec.Body.String())
	}

	// Empty company -> 200 with [] (not null) collections.
	emptyID, _, err := m.pg.Companies().UpsertCompany(marker+"-empty", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(emptyID, true) })
	rec = call(emptyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty company status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"by_day":null`) || strings.Contains(rec.Body.String(), `"items":null`) {
		t.Fatalf("empty collections must be [] not null: %s", rec.Body.String())
	}
	var empty db.CompanyAssetAnalytics
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if len(empty.Growth.ByDay) != 0 || empty.Growth.Totals.Total != 0 {
		t.Fatalf("empty company growth = %+v", empty.Growth)
	}
}

