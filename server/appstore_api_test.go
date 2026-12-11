package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAppStoreSearchImportAndManualRows(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"resultCount":1,"results":[{
			"trackId":987654321,
			"bundleId":"com.example.suncrow-test",
			"trackName":"Suncrow Test App",
			"artistName":"Example Inc.",
			"primaryGenreName":"Business",
			"description":"fixture",
			"artworkUrl512":"https://example.com/icon.png",
			"trackViewUrl":"https://apps.apple.com/app/id987654321",
			"version":"1.2.3"
		}]}`))
	}))
	defer store.Close()

	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("appstore-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.Companies().DeleteCompany(companyID) })

	rec, _ := h.do(http.MethodPut, "/api/asset-sources/appstore/config", h.token, map[string]any{
		"enabled":  true,
		"base_url": store.URL,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
	}

	rec, out := h.do(http.MethodPost, "/api/asset-sources/appstore/search", h.token, map[string]any{
		"company_id":         companyID,
		"term":               "suncrow",
		"country":            "US",
		"limit":              5,
		"import":             true,
		"confirm_authorized": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	if got := int(out["imported"].(float64)); got != 1 {
		t.Fatalf("imported = %d, body=%s", got, rec.Body.String())
	}

	var platform string
	if err := h.s.m.pg.QueryRow(`SELECT COALESCE(extra->>'platform','') FROM assets WHERE bundle_id=$1`, "com.example.suncrow-test").Scan(&platform); err != nil {
		t.Fatal(err)
	}
	if platform != "ios" {
		t.Fatalf("platform = %q", platform)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE bundle_id=$1`, "com.example.suncrow-test")
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE app_name=$1 AND type='app'`, "Mini Program Fixture")
	})

	rec, out = h.do(http.MethodPost, "/api/asset-sources/appstore/import", h.token, map[string]any{
		"company_id":         companyID,
		"confirm_authorized": true,
		"rows": []map[string]any{{
			"platform":  "miniprogram",
			"name":      "Mini Program Fixture",
			"bundle_id": "gh_1234567890",
			"category":  "tools",
			"developer": "Example Inc.",
		}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("manual import: %d %s", rec.Code, rec.Body.String())
	}
	if got := int(out["imported"].(float64)); got != 1 {
		t.Fatalf("manual imported = %d", got)
	}
}
