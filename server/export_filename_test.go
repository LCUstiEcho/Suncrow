package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestExportFilenameIncludesCompanyName(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 30, 45, 0, time.UTC)
	companyID := int64(7)

	got := companyAssetsExportFilenameV2(companyID, "Acme / 星云", "xlsx", now)
	want := "suncrow-company-Acme-星云-assets-20261225-153045.xlsx"
	if got != want {
		t.Fatalf("company export filename = %q, want %q", got, want)
	}

	rec := httptest.NewRecorder()
	setExportContentDisposition(rec, got)
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.Contains(disposition, `filename="suncrow-company-Acme-assets-20261225-153045.xlsx"`) {
		t.Fatalf("ASCII fallback missing: %q", disposition)
	}
	if !strings.Contains(disposition, "filename*=UTF-8''suncrow-company-Acme-%E6%98%9F%E4%BA%91-assets-20261225-153045.xlsx") {
		t.Fatalf("UTF-8 filename missing: %q", disposition)
	}

	assetName := assetExportFilename(assetListQuery{companyID: companyID}, "Acme", "", "xlsx", now)
	if assetName != "suncrow-assets-Acme-20261225-153045.xlsx" {
		t.Fatalf("asset export filename = %q", assetName)
	}

	scope := db.AssetOwnerScope{
		Kind:        "company",
		CompanyID:   &companyID,
		Value:       "company:7",
		CompanyName: "Acme",
	}
	planeName := planeExportFilename("intranet", scope, "host", "xlsx", now)
	if planeName != "suncrow-intranet-assets-Acme-host-20261225-153045.xlsx" {
		t.Fatalf("plane export filename = %q", planeName)
	}
}
