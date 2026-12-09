package server

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCompanyScopeAllowsURL(t *testing.T) {
	rules := []db.ScopeRule{
		{Kind: "domain", Domain: "example.com"},
		{Kind: "cidr", Net: "10.10.0.0/16"},
		{Kind: "keyword", Value: "internal"},
	}
	cases := []struct {
		url  string
		want bool
	}{
		{"https://example.com/", true},
		{"https://app.example.com/login", true},
		{"https://example.net/", false},
		{"http://10.10.4.5:8080/", true},
		{"http://10.11.4.5/", false},
		{"https://internal/", false},
		{"ftp://example.com/file", false},
	}
	for _, tc := range cases {
		if got := companyScopeAllowsURL(rules, tc.url); got != tc.want {
			t.Errorf("companyScopeAllowsURL(%q)=%v, want %v", tc.url, got, tc.want)
		}
	}
	if companyScopeAllowsURL(nil, "https://example.com/") {
		t.Fatal("empty scope must not authorize any fetch")
	}
}

func TestNormalizePageTextStripsMarkup(t *testing.T) {
	got := normalizePageText(`<html><style>.x{}</style><script>alert(1)</script>
<h1>Hello &amp; welcome</h1><!-- comment --><p>world</p></html>`, "text/html; charset=utf-8")
	if strings.Contains(got, "alert") || strings.Contains(got, "<h1>") || strings.Contains(got, "comment") {
		t.Fatalf("markup was not stripped: %q", got)
	}
	if !strings.Contains(got, "Hello & welcome") || !strings.Contains(got, "world") {
		t.Fatalf("visible text missing: %q", got)
	}
}
