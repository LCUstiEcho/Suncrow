package server

import (
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCPEVendorProductAndVersion(t *testing.T) {
	cases := []struct {
		cpe     string
		vendor  string
		product string
		version string
	}{
		{"cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*", "apache", "http-server", "2.4.58"},
		{"cpe:/a:nginx:nginx:1.24.0", "nginx", "nginx", "1.24.0"},
	}
	for _, c := range cases {
		vendor, product := cpeVendorProduct(c.cpe)
		if vendor != c.vendor || product != c.product {
			t.Fatalf("cpeVendorProduct(%q) = %q/%q, want %q/%q", c.cpe, vendor, product, c.vendor, c.product)
		}
		if got := cpeVersion(c.cpe); got != c.version {
			t.Fatalf("cpeVersion(%q) = %q, want %q", c.cpe, got, c.version)
		}
	}
}

func TestVersionsCompatible(t *testing.T) {
	if !versionsCompatible("2.4.58", "2.4.5") {
		t.Fatal("prefix versions should be compatible")
	}
	if versionsCompatible("2.4.58", "2.4.50") {
		t.Fatal("unrelated patch versions must not match")
	}
	if !versionsCompatible("2.4.58", "") {
		t.Fatal("an unspecified CVE version should match")
	}
}

func TestRiskMatchIndexMatchesCPEAndProduct(t *testing.T) {
	assets := []db.RiskIntelAsset{
		{
			ID:        1,
			CompanyID: 10,
			Version:   "2.4.58",
			CPEs:      []string{"cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*"},
		},
		{
			ID:        2,
			CompanyID: 20,
			Product:   "nginx",
			Version:   "1.24.0",
			Tech:      []string{"nginx"},
		},
	}
	idx := newRiskMatchIndex(assets)

	assetIDs, companyIDs := idx.match("apache", "http server", idx.cpesForVendorProduct("Apache", "HTTP Server"))
	if !reflect.DeepEqual(assetIDs, []int64{1}) || !reflect.DeepEqual(companyIDs, []int64{10}) {
		t.Fatalf("KEV vendor/product match = %v/%v, want [1]/[10]", assetIDs, companyIDs)
	}

	assetIDs, companyIDs = idx.match("", "nginx", nil)
	if !reflect.DeepEqual(assetIDs, []int64{2}) || !reflect.DeepEqual(companyIDs, []int64{20}) {
		t.Fatalf("product token match = %v/%v, want [2]/[20]", assetIDs, companyIDs)
	}
}

func TestRiskMatchIndexRejectsIncompatibleVersion(t *testing.T) {
	assets := []db.RiskIntelAsset{
		{
			ID:      1,
			Version: "2.4.58",
			CPEs:    []string{"cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*"},
		},
	}
	idx := newRiskMatchIndex(assets)
	assetIDs, _ := idx.match("apache", "http_server", []string{
		"cpe:2.3:a:apache:http_server:2.4.50:*:*:*:*:*:*:*",
	})
	if len(assetIDs) != 0 {
		t.Fatalf("incompatible version matched assets: %v", assetIDs)
	}
}

func TestNormalizeDateAndSeverity(t *testing.T) {
	if got := normalizeDate("2026-12-11T09:30:00.000"); got != "2026-12-11" {
		t.Fatalf("normalizeDate = %q", got)
	}
	if got := severityFromScore(9.8); got != "critical" {
		t.Fatalf("severityFromScore(9.8) = %q", got)
	}
	if got := severityFromScore(7.0); got != "high" {
		t.Fatalf("severityFromScore(7.0) = %q", got)
	}
	if got := severityFromScore(4.0); got != "medium" {
		t.Fatalf("severityFromScore(4.0) = %q", got)
	}
	if got := severityFromScore(1.0); got != "low" {
		t.Fatalf("severityFromScore(1.0) = %q", got)
	}
}

func TestTruncateTextKeepsValidUTF8(t *testing.T) {
	if got := truncateText("漏洞\xc5\xe2描述", 4); !utf8.ValidString(got) {
		t.Fatalf("truncateText returned invalid UTF-8: %q", got)
	}
	if got := truncateText("漏洞日历", 2); got != "漏洞…" {
		t.Fatalf("truncateText cut runes incorrectly: %q", got)
	}
}
