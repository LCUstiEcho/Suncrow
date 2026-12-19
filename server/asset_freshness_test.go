package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetFreshnessCSVAndJSONExportColumns(t *testing.T) {
	asset := &db.Asset{ID: 9, Type: "subdomain", Domain: "freshness.test", Freshness: "active"}
	csvIndex := -1
	for i, column := range assetExportColumns {
		if column == "freshness" {
			csvIndex = i
			break
		}
	}
	if csvIndex < 0 {
		t.Fatal("external export columns do not contain freshness")
	}
	assetRow := assetCSVRow(asset)
	if len(assetRow) != len(assetExportColumns) || assetRow[csvIndex] != "active" {
		t.Fatalf("external CSV freshness = %q (row columns=%d, header=%d)", assetRow[csvIndex], len(assetRow), len(assetExportColumns))
	}

	item := db.AssetPlaneItem{RefID: 10, Kind: "host", Name: "host.freshness.test", Freshness: "stale"}
	planeIndex := -1
	for i, column := range assetPlaneExportColumns() {
		if column == "freshness" {
			planeIndex = i
			break
		}
	}
	if planeIndex < 0 {
		t.Fatal("plane export columns do not contain freshness")
	}
	planeRow := assetPlaneExportCSVRow(item)
	if len(planeRow) != len(assetPlaneExportColumns()) || planeRow[planeIndex] != "stale" {
		t.Fatalf("plane CSV freshness = %q (row columns=%d, header=%d)", planeRow[planeIndex], len(planeRow), len(assetPlaneExportColumns()))
	}
	if record := assetPlaneExportJSONRecord(item); record["freshness"] != "stale" {
		t.Fatalf("plane JSON freshness = %#v, want stale", record["freshness"])
	}
}

func TestParseAssetListQueryFreshness(t *testing.T) {
	for _, value := range []string{"", "active", "aging", "stale"} {
		query, err := parseAssetListQuery(url.Values{"freshness": []string{value}})
		if err != nil {
			t.Fatalf("freshness %q rejected: %v", value, err)
		}
		if query.freshness != value {
			t.Fatalf("freshness %q parsed as %q", value, query.freshness)
		}
	}
	if _, err := parseAssetListQuery(url.Values{"freshness": []string{"future"}}); err == nil || err.Error() != "invalid_freshness" {
		t.Fatalf("invalid freshness error = %v, want invalid_freshness", err)
	}
}

func TestAssetFreshnessAPIsRejectInvalidParam(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("freshness-api-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })

	externalReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/assets?freshness=future&company_id=%d", companyID), nil)
	externalRec := httptest.NewRecorder()
	s.listAssets(externalRec, externalReq)
	if externalRec.Code != http.StatusBadRequest || !strings.Contains(externalRec.Body.String(), "invalid_freshness") {
		t.Fatalf("external invalid freshness status=%d body=%s", externalRec.Code, externalRec.Body.String())
	}

	planeReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/intranet/items?freshness=future&company_id=%d", companyID), nil)
	planeReq.SetPathValue("plane", db.AssetPlaneIntranet)
	planeRec := httptest.NewRecorder()
	s.listAssetPlaneItems(planeRec, planeReq)
	if planeRec.Code != http.StatusBadRequest || !strings.Contains(planeRec.Body.String(), "invalid_freshness") {
		t.Fatalf("plane invalid freshness status=%d body=%s", planeRec.Code, planeRec.Body.String())
	}
}
