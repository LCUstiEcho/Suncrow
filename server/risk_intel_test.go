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
	if versionsCompatible("2.4.58", "2.4.5") {
		t.Fatal("a shorter numeric version must not match by prefix")
	}
	if versionsCompatible("2.4.58", "2.4.50") {
		t.Fatal("unrelated patch versions must not match")
	}
	if !versionsCompatible("v2.4.58", "2.4.58") {
		t.Fatal("normalized equivalent versions should match")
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

	matches := idx.match("apache", "http server", idx.cpesForVendorProduct("Apache", "HTTP Server"), db.RiskMatchRuleSet{})
	if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("KEV vendor/product match = %v, want [1]", got)
	}

	matches = idx.match("", "nginx", nil, db.RiskMatchRuleSet{})
	if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, []int64{2}) {
		t.Fatalf("product token match = %v, want [2]", got)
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
	matches := idx.match("apache", "http_server", []string{
		"cpe:2.3:a:apache:http_server:2.4.50:*:*:*:*:*:*:*",
	}, db.RiskMatchRuleSet{})
	if len(matches) != 0 {
		t.Fatalf("incompatible version matched assets: %v", matchedAssetIDs(matches))
	}
}

func TestRiskMatchIndexRejectsGenericProductWords(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{
		{
			ID:   1,
			Tech: []string{"Google Tag Manager", "Microsoft Advertising", "Azure Front Door", "Facebook Pixel:2.9.444"},
		},
		{
			ID:          2,
			Tech:        []string{"Craft CMS", "Cloudflare edge", "webmail SPA shell", "Android runtime", "Apache HTTP Server"},
			WebServer:   "awselb edge",
			ServiceName: "Web Server",
		},
	})

	cases := []struct {
		vendor  string
		product string
	}{
		{"android", "Pixel"},
		{"microsoft", "Microsoft"},
		{"cisco", "Catalyst SD-WAN Manager"},
		{"microsoft", "Azure API Management (APIM)"},
		{"typo3", "TYPO3 CMS"},
		{"microsoft", "Microsoft Edge"},
		{"commvault", "Commvault Web Server"},
		{"roundcube", "Roundcube Webmail"},
		{"android", "Android Runtime"},
		{"apache", "Apache HTTP Server"},
	}
	for _, tc := range cases {
		if matches := idx.match(tc.vendor, tc.product, nil, db.RiskMatchRuleSet{}); len(matches) != 0 {
			t.Fatalf("%s/%s matched unrelated fingerprint fields: %v", tc.vendor, tc.product, matchedAssetIDs(matches))
		}
	}
}

func TestRiskMatchIndexMatchesDistinctiveProductFingerprints(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{
		{ID: 1, Tech: []string{"Craft CMS"}},
		{ID: 2, Tech: []string{"APISIX"}},
		{ID: 3, Tech: []string{"Ruby on Rails"}},
		{ID: 4, Tech: []string{"Metabase"}},
		{ID: 5, Tech: []string{"PHP"}},
		{ID: 6, Tech: []string{"jQuery"}},
		{ID: 7, Tech: []string{"Vite"}},
		{ID: 8, Tech: []string{"TYPO3 CMS"}},
	})

	cases := []struct {
		vendor  string
		product string
		want    int64
	}{
		{"craftcms", "Craft CMS", 1},
		{"apache", "APISIX", 2},
		{"rails", "Ruby on Rails", 3},
		{"metabase", "Metabase", 4},
		{"php", "PHP", 5},
		{"jquery", "jQuery", 6},
		{"vite", "Vite", 7},
		{"typo3", "TYPO3 CMS", 8},
	}
	for _, tc := range cases {
		matches := idx.match(tc.vendor, tc.product, nil, db.RiskMatchRuleSet{})
		if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, []int64{tc.want}) {
			t.Fatalf("%s/%s matched assets = %v, want [%d]", tc.vendor, tc.product, got, tc.want)
		}
		if !reflect.DeepEqual(matches[0].Reasons, []string{"product_name_fingerprint"}) {
			t.Fatalf("%s/%s reasons = %v", tc.vendor, tc.product, matches[0].Reasons)
		}
	}
}

func TestRiskMatchIndexMatchesCompleteProductPhraseAndAlias(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{
		{ID: 1, Tech: []string{"Cisco Catalyst 9800 Wireless Controller"}},
		{ID: 2, Tech: []string{"Cisco Catalyst SD-WAN Manager"}},
		{ID: 3, Tech: []string{"Ivanti CSA"}},
		{ID: 4, Tech: []string{"Microsoft IIS"}},
		{ID: 5, Tech: []string{"nginx 1.24.0"}},
	})

	cases := []struct {
		name    string
		vendor  string
		product string
		want    []int64
	}{
		{"complete phrase", "cisco", "Catalyst SD-WAN Manager", []int64{2}},
		{"parenthetical alias", "ivanti", "Cloud Services Appliance (CSA)", []int64{3}},
		{"acronym alias", "microsoft", "Internet Information Services (IIS)", []int64{4}},
		{"single distinctive product", "", "nginx", []int64{5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := idx.match(tc.vendor, tc.product, nil, db.RiskMatchRuleSet{})
			if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("matched assets = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRiskMatchIndexAppliesCPEVersionToProductFallback(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID:      1,
		Version: "1.24.0",
		Tech:    []string{"nginx 1.24.0"},
	}})

	incompatible := idx.match("f5", "nginx", []string{
		"cpe:2.3:a:f5:nginx:1.23.0:*:*:*:*:*:*:*",
	}, db.RiskMatchRuleSet{})
	if len(incompatible) != 0 {
		t.Fatalf("incompatible fallback matched assets: %v", matchedAssetIDs(incompatible))
	}
	compatible := idx.match("f5", "nginx", []string{
		"cpe:2.3:a:f5:nginx:1.24.0:*:*:*:*:*:*:*",
	}, db.RiskMatchRuleSet{})
	if got := matchedAssetIDs(compatible); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("compatible fallback matched assets = %v, want [1]", got)
	}
}

func matchedAssetIDs(matches []db.RiskIntelMatch) []int64 {
	ids := make([]int64, 0, len(matches))
	for _, match := range matches {
		ids = append(ids, match.AssetID)
	}
	return ids
}

func TestRiskMatchIndexReturnsEveryMatchInStableOrder(t *testing.T) {
	assets := make([]db.RiskIntelAsset, 0, 650)
	for index := int64(1); index <= 650; index++ {
		assets = append(assets, db.RiskIntelAsset{
			ID: index, RefID: index + 1000, CompanyID: index,
			Product: "nginx", Version: "1.24.0",
		})
	}
	idx := newRiskMatchIndex(assets)

	first := idx.match("", "nginx", nil, db.RiskMatchRuleSet{})
	second := idx.match("", "nginx", nil, db.RiskMatchRuleSet{})
	if len(first) != 650 {
		t.Fatalf("complete match count = %d, want 650", len(first))
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("identical matcher input produced a different order")
	}
	if first[0].AssetID != 1 || first[len(first)-1].AssetID != 650 {
		t.Fatalf("matches are not asset-id ordered: first=%d last=%d", first[0].AssetID, first[len(first)-1].AssetID)
	}
	if first[0].CompanyID != 1 || first[len(first)-1].CompanyID != 650 {
		t.Fatalf("company ids were dropped: first=%d last=%d", first[0].CompanyID, first[len(first)-1].CompanyID)
	}
	if !reflect.DeepEqual(first[0].Reasons, []string{"product_name_fingerprint"}) {
		t.Fatalf("match reasons = %v", first[0].Reasons)
	}
}

func TestRiskMatchIndexReturnsEmptySetInsteadOfKeepingOldMatches(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 9, RefID: 90, Product: "nginx", Version: "1.24.0",
	}})
	matches := idx.match("apache", "http server", []string{
		"cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*",
	}, db.RiskMatchRuleSet{})
	if matches == nil || len(matches) != 0 {
		t.Fatalf("non-matching input should return a non-nil empty set, got %#v", matches)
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

func TestParseNVDFeedReadsCVSSv31AndV2Fallback(t *testing.T) {
	body := []byte(`{"totalResults":2,"vulnerabilities":[
		{"cve":{"id":"CVE-2024-0001","published":"2024-01-02T03:04:05.000","descriptions":[{"lang":"en","value":"Example bug"}],"metrics":{"cvssMetricV31":[{"cvssData":{"baseScore":9.8,"baseSeverity":"CRITICAL"}}]},"configurations":[{"nodes":[{"cpeMatch":[{"criteria":"cpe:2.3:a:acme:widget:1.0:*:*:*:*:*:*:*","vulnerable":true}]}]}]}},
		{"cve":{"id":"CVE-2017-0144","published":"2017-03-14T00:00:00.000","descriptions":[{"lang":"en","value":"Legacy bug"}],"metrics":{"cvssMetricV2":[{"cvssData":{"baseScore":9.3},"baseSeverity":"HIGH"}]}}}
	]}`)
	entries, total, err := parseNVDFeed(body)
	if err != nil {
		t.Fatalf("parseNVDFeed error: %v", err)
	}
	if total != 2 || len(entries) != 2 {
		t.Fatalf("parseNVDFeed total=%d entries=%d, want 2/2", total, len(entries))
	}
	if entries[0].CVSS != 9.8 || entries[0].Severity != "critical" {
		t.Fatalf("v3.1 score = %v/%q, want 9.8/critical", entries[0].CVSS, entries[0].Severity)
	}
	if entries[0].Vendor != "acme" || entries[0].Product != "widget" || len(entries[0].CPEs) != 1 {
		t.Fatalf("v3.1 CPE fields = %q/%q/%v", entries[0].Vendor, entries[0].Product, entries[0].CPEs)
	}
	if entries[1].CVSS != 9.3 || entries[1].Severity != "high" {
		t.Fatalf("v2 fallback score = %v/%q, want 9.3/high", entries[1].CVSS, entries[1].Severity)
	}
}
