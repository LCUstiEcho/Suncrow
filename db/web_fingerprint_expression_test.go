package db

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func compileTestExpression(t *testing.T, expr fingerprintExpression) WebFingerprintExpressionRule {
	t.Helper()
	if !compileExpression(&expr) {
		t.Fatal("test expression did not compile")
	}
	return WebFingerprintExpressionRule{
		Technology: "Test Product",
		Roots:      expr.Roots,
		Anchors:    expressionAnchors(expr.Roots),
	}
}

func TestMatchWebFingerprintExpressionNestedLogic(t *testing.T) {
	rule := compileTestExpression(t, fingerprintExpression{Roots: []fingerprintExprNode{{
		Logic: "AND",
		Conditions: []fingerprintExprNode{
			{Location: "header", MatchType: "contains", Pattern: "server: acme"},
			{Logic: "OR", Conditions: []fingerprintExprNode{
				{Location: "title", MatchType: "contains", Pattern: "Acme Console"},
				{Location: "body", MatchType: "contains", Pattern: "acme-console.js"},
			}},
			{Location: "header", MatchType: "not_contains", Pattern: "couchdb"},
		},
	}}})
	asset := &ingest.Asset{
		Type:                "service",
		URL:                 "https://app.example.com/",
		PageTitle:           "Acme Console",
		ResponseHeaders:     map[string][]string{"Server": {"acme/1.0"}},
		ResponseBodyPreview: "<script src=\"/static/acme-console.js\"></script>",
	}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); !reflect.DeepEqual(got, []string{"Test Product"}) {
		t.Fatalf("matched = %v", got)
	}
	asset.ResponseHeaders["X-Powered-By"] = []string{"couchdb"}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 0 {
		t.Fatalf("negative condition did not suppress match: %v", got)
	}
}

func TestMatchWebFingerprintExpressionRequiresAvailableField(t *testing.T) {
	rule := compileTestExpression(t, fingerprintExpression{Roots: []fingerprintExprNode{{
		Logic: "AND",
		Conditions: []fingerprintExprNode{
			{Location: "body", MatchType: "contains", Pattern: "unique-body-marker"},
			{Location: "body", MatchType: "not_contains", Pattern: "couchdb"},
		},
	}}})
	asset := &ingest.Asset{Type: "service", URL: "https://app.example.com/", PageTitle: "No body"}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 0 {
		t.Fatalf("missing body must not satisfy contains or not_contains: %v", got)
	}
}

func TestMatchWebFingerprintExpressionOrRuleUsesBranchAnchors(t *testing.T) {
	rule := compileTestExpression(t, fingerprintExpression{Roots: []fingerprintExprNode{{
		Logic: "OR",
		Conditions: []fingerprintExprNode{
			{Location: "title", MatchType: "contains", Pattern: "left-branch"},
			{Location: "title", MatchType: "contains", Pattern: "right-branch"},
		},
	}}})
	if !reflect.DeepEqual(rule.Anchors, []string{"left-branch", "right-branch"}) {
		t.Fatalf("OR root anchors = %v", rule.Anchors)
	}
	asset := &ingest.Asset{Type: "service", URL: "https://app.example.com/", PageTitle: "right-branch"}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 1 {
		t.Fatalf("OR rule failed to match through its branch anchor: %v", got)
	}
	asset.PageTitle = "unrelated"
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 0 {
		t.Fatalf("OR rule matched without either branch anchor: %v", got)
	}
}

func TestMatchWebFingerprintExpressionRequiresAnchor(t *testing.T) {
	rule := compileTestExpression(t, fingerprintExpression{Roots: []fingerprintExprNode{
		{
			Logic: "AND",
			Conditions: []fingerprintExprNode{
				{Location: "header", MatchType: "contains", Pattern: "x-acme-marker"},
			},
		},
		{
			Logic: "OR",
			Conditions: []fingerprintExprNode{{
				Logic: "AND",
				Conditions: []fingerprintExprNode{
					{Location: "header", MatchType: "not_contains", Pattern: "x-benign"},
				},
			}},
		},
	}})
	if len(rule.Anchors) != 0 {
		t.Fatalf("ambiguous rule unexpectedly has anchors: %v", rule.Anchors)
	}
	asset := &ingest.Asset{
		Type:            "service",
		URL:             "https://benign.example.com/",
		ResponseHeaders: map[string][]string{"Content-Type": {"text/html"}},
	}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 0 {
		t.Fatalf("anchorless rule must be quarantined: %v", got)
	}
}

func TestExpressionSummaryCountsConditions(t *testing.T) {
	expr := fingerprintExpression{Roots: []fingerprintExprNode{
		{
			Logic: "AND",
			Conditions: []fingerprintExprNode{
				{Location: "header", MatchType: "contains", Pattern: "server: acme"},
				{Location: "body", MatchType: "contains", Pattern: "acme.js"},
				{Location: "body", MatchType: "not_contains", Pattern: "couchdb"},
			},
		},
		{
			Logic: "AND",
			Conditions: []fingerprintExprNode{
				{Location: "title", MatchType: "contains", Pattern: "Acme"},
			},
		},
	}}
	if !compileExpression(&expr) {
		t.Fatal("expression did not compile")
	}
	got := expressionSummary(expr.Roots)
	for _, want := range []string{"header contains ×1", "body contains ×1", "body not_contains ×1", "title contains ×1", "OR alternatives"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary = %q, missing %q", got, want)
		}
	}
}

func TestBundledScopeSentryPackCompiles(t *testing.T) {
	pack, err := readBundledFingerprintPack()
	if err != nil {
		t.Fatal(err)
	}
	if pack.License != "AGPL-3.0" || pack.SourceURL == "" || pack.UpstreamCommit == "" {
		t.Fatalf("pack provenance incomplete: %+v", pack)
	}
	if len(pack.Rules) < 6000 {
		t.Fatalf("bundled pack has %d rules, want at least 6000", len(pack.Rules))
	}
	seen := make(map[string]bool, len(pack.Rules))
	for _, rule := range pack.Rules {
		if rule.FingerprintID == "" || rule.Name == "" || rule.Technology == "" {
			t.Fatalf("rule has empty identity: %+v", rule)
		}
		if seen[rule.FingerprintID] {
			t.Fatalf("duplicate fingerprint id %q", rule.FingerprintID)
		}
		seen[rule.FingerprintID] = true
		expr := rule.Expression
		if !compileExpression(&expr) {
			t.Fatalf("rule %s did not compile", rule.FingerprintID)
		}
	}
}

func TestBundledScopeSentryPackMatchesFromDatabase(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	packages, err := d.ListWebFingerprintExpressionPackages()
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 || packages[0].Count < 6000 || packages[0].License != "AGPL-3.0" {
		t.Fatalf("packages = %+v", packages)
	}
	rules, err := d.ListWebFingerprintExpressionRules()
	if err != nil {
		t.Fatal(err)
	}
	asset := &ingest.Asset{
		Type:            "service",
		URL:             "https://router.example.com/",
		ResponseHeaders: map[string][]string{"Server": {"YAMAHA RTX1200"}},
	}
	got := matchWebFingerprintExpressionRules(rules, asset)
	if !slices.Contains(got, "YAMAHA-RTX1200") {
		t.Fatalf("matched = %v, want YAMAHA-RTX1200", got)
	}
	bodyAsset := &ingest.Asset{
		Type: "service",
		URL:  "https://oa.example.com/",
		ResponseBodyPreview: "var _usermenusurl = '/AppCenter/Functions/GetUserMenu';" +
			"<title>Jurassic</title>",
	}
	got = matchWebFingerprintExpressionRules(rules, bodyAsset)
	if !slices.Contains(got, "Jurassic Software - Application Management System") {
		t.Fatalf("body matched = %v, want Jurassic", got)
	}
	page, total, err := d.ListWebFingerprintExpressionRulesPage("Jurassic", "", "", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total < 1 || len(page) == 0 || !strings.Contains(page[0].Summary, "body contains") {
		t.Fatalf("page total=%d rules=%+v", total, page)
	}
	facets, err := d.ListWebFingerprintExpressionFacets(40)
	if err != nil {
		t.Fatal(err)
	}
	if len(facets.Categories) == 0 || len(facets.Companies) == 0 {
		t.Fatalf("facets = %+v", facets)
	}
	category := facets.Categories[0]
	filtered, filteredTotal, err := d.ListWebFingerprintExpressionRulesPage("", category.Value, "", 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	if filteredTotal != category.Count || len(filtered) == 0 {
		t.Fatalf("category %q total=%d facet=%d rules=%+v", category.Value, filteredTotal, category.Count, filtered)
	}
	for _, rule := range filtered {
		if rule.ParentCategory != category.Value && rule.Category != category.Value {
			t.Fatalf("category filter leaked rule: %+v", rule)
		}
	}
	company := facets.Companies[0]
	filtered, filteredTotal, err = d.ListWebFingerprintExpressionRulesPage("", "", company.Value, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	if filteredTotal != company.Count || len(filtered) == 0 {
		t.Fatalf("company %q total=%d facet=%d rules=%+v", company.Value, filteredTotal, company.Count, filtered)
	}
}

func BenchmarkMatchBundledScopeSentry(b *testing.B) {
	pack, err := readBundledFingerprintPack()
	if err != nil {
		b.Fatal(err)
	}
	rules := make([]WebFingerprintExpressionRule, 0, len(pack.Rules))
	for _, seed := range pack.Rules {
		expr := seed.Expression
		if !compileExpression(&expr) {
			b.Fatalf("rule %s did not compile", seed.FingerprintID)
		}
		rules = append(rules, WebFingerprintExpressionRule{
			Technology: seed.Technology,
			Roots:      expr.Roots,
			Anchors:    expressionAnchors(expr.Roots),
		})
	}
	asset := &ingest.Asset{
		Type:      "service",
		URL:       "https://app.example.com/",
		PageTitle: "Acme Portal",
		ResponseHeaders: map[string][]string{
			"Server":       {"nginx/1.24.0"},
			"X-Powered-By": {"PHP/8.2"},
		},
		ResponseBodyPreview: "<!doctype html><html><head><title>Acme</title></head><body>" + strings.Repeat("menu ", 1600) + "</body></html>",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = matchWebFingerprintExpressionRules(rules, asset)
	}
}
