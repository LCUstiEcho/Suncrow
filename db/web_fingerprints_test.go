package db

import (
	"reflect"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestMatchWebFingerprintRules(t *testing.T) {
	rules := []WebFingerprintRule{
		{Field: "title", MatchType: "contains", Pattern: "grafana", Technology: "Grafana", Enabled: true},
		{Field: "webserver", MatchType: "prefix", Pattern: "nginx", Technology: "Nginx", Enabled: true},
		{Field: "technology", MatchType: "equals", Pattern: "react", Technology: "React SPA", Enabled: true},
		{Field: "favicon", MatchType: "equals", Pattern: "-12345", Technology: "Known Panel", Enabled: true},
		{Field: "url", MatchType: "regex", Pattern: `^https://[^/]+/admin`, Technology: "Admin Console", Enabled: true},
		{Field: "title", MatchType: "contains", Pattern: "disabled", Technology: "Disabled Rule", Enabled: false},
	}
	asset := &ingest.Asset{
		Type:         "service",
		URL:          "https://app.example.com/admin",
		PageTitle:    "Grafana Login",
		WebServer:    "nginx/1.24.0",
		Technologies: []string{"React", "Grafana"},
		FaviconMMH3:  "-12345",
	}
	got := matchWebFingerprintRules(rules, asset)
	want := []string{"Nginx", "React SPA", "Known Panel", "Admin Console"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("matched technologies = %v, want %v", got, want)
	}
}

func TestNormalizeWebFingerprintRuleRejectsInvalidRegex(t *testing.T) {
	_, err := normalizeWebFingerprintRule(WebFingerprintRule{
		Name: "bad regex", Field: "title", MatchType: "regex", Pattern: "(", Technology: "X",
	})
	if err == nil {
		t.Fatal("invalid regex was accepted")
	}
}

func TestBuiltinFingerprintRulesAreValid(t *testing.T) {
	if builtinFingerprintVersion != "2" {
		t.Fatalf("builtinFingerprintVersion = %q, want 2", builtinFingerprintVersion)
	}
	if len(builtinFingerprintRules) < 350 {
		t.Fatalf("builtin fingerprint pack has %d rules, want at least 350", len(builtinFingerprintRules))
	}
	seen := make(map[string]bool, len(builtinFingerprintRules))
	blocked := map[string]bool{
		"admin": true, "console": true, "dashboard": true, "index": true,
		"login": true, "portal": true, "system": true, "vpn": true,
	}
	for _, rule := range builtinFingerprintRules {
		if seen[rule.name] {
			t.Errorf("duplicate builtin fingerprint name %q", rule.name)
		}
		seen[rule.name] = true
		if blocked[strings.ToLower(strings.TrimSpace(rule.pattern))] {
			t.Errorf("%s uses an over-broad pattern %q", rule.name, rule.pattern)
		}
		_, err := normalizeWebFingerprintRule(WebFingerprintRule{
			Name:       "builtin/" + rule.name,
			Field:      rule.field,
			MatchType:  rule.matchType,
			Pattern:    rule.pattern,
			Technology: rule.technology,
			Enabled:    true,
			Priority:   rule.priority,
		})
		if err != nil {
			t.Errorf("%s: %v", rule.name, err)
		}
	}
}
