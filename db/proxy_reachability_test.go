package db

import (
	"strings"
	"testing"
)

func TestProxyScopeAllowsTarget(t *testing.T) {
	scopes := []ProxyScopeEntry{
		{Kind: "domain", Value: "corp.example"},
		{Kind: "cidr", Value: "10.10.0.0/16"},
		{Kind: "cidr", Value: "fd00:10::/48"},
	}
	cases := []struct {
		target string
		want   bool
	}{
		{"10.10.1.5", true},
		{"10.11.1.5", false},
		{"fd00:10::1", true},
		{"fd00:11::1", false},
		{"corp.example", true},
		{"dc1.corp.example", true},
		{"evilcorp.example", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := ProxyScopeAllowsTarget(scopes, tc.target); got != tc.want {
			t.Errorf("ProxyScopeAllowsTarget(%q) = %v, want %v", tc.target, got, tc.want)
		}
	}
}

func TestProxyScopeAllowsTargetRequiresMatchingKind(t *testing.T) {
	domainsOnly := []ProxyScopeEntry{{Kind: "domain", Value: "corp.example"}}
	if ProxyScopeAllowsTarget(domainsOnly, "10.10.1.5") {
		t.Fatal("a domain-only scope must not authorize a literal IP")
	}
	cidrsOnly := []ProxyScopeEntry{{Kind: "cidr", Value: "10.10.0.0/16"}}
	if ProxyScopeAllowsTarget(cidrsOnly, "dc1.corp.example") {
		t.Fatal("a CIDR-only scope must not authorize a domain before the tunnel resolves it")
	}
}

func TestNormalizeProbeScope(t *testing.T) {
	cases := []struct {
		kind, domain, cidr, wantKind, wantValue string
		ok                                      bool
	}{
		{"root_domain", "*.Corp.Example.", "", "domain", "corp.example", true},
		{"ip", "", "10.10.1.5", "cidr", "10.10.1.5/32", true},
		{"cidr", "", "10.10.0.0/16", "cidr", "10.10.0.0/16", true},
		{"other", "", "10.0.0.0/8", "", "", false},
	}
	for _, tc := range cases {
		entry, ok, err := normalizeProbeScope(tc.kind, tc.domain, tc.cidr)
		if err != nil {
			t.Fatalf("normalizeProbeScope(%q) error: %v", tc.kind, err)
		}
		if ok != tc.ok || entry.Kind != tc.wantKind || entry.Value != tc.wantValue {
			t.Errorf("normalizeProbeScope(%q,%q,%q) = %+v,%v want %s/%s,%v",
				tc.kind, tc.domain, tc.cidr, entry, ok, tc.wantKind, tc.wantValue, tc.ok)
		}
	}
}

func TestParseAuthorizationScope(t *testing.T) {
	scopes, err := parseAuthorizationScope([]byte(`{
		"domains": ["Corp.Example.", "corp.example"],
		"cidrs": ["10.10.0.0/16", "10.10.1.0/24"]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 3 {
		t.Fatalf("scopes = %+v, want 3 deduplicated entries", scopes)
	}
	if scopes[0].Kind != "cidr" || scopes[0].Value != "10.10.0.0/16" {
		t.Fatalf("first scope = %+v", scopes[0])
	}
}

func TestParseAuthorizationScopeRejectsMalformedJSON(t *testing.T) {
	if _, err := parseAuthorizationScope([]byte(`{"domains":`)); err == nil {
		t.Fatal("parseAuthorizationScope accepted malformed JSON")
	}
	if _, err := parseAuthorizationScope([]byte(`{"cidrs":["not-a-cidr"]}`)); err == nil ||
		!strings.Contains(err.Error(), "scope_snapshot") {
		t.Fatalf("error = %v, want invalid scope_snapshot", err)
	}
	if _, err := parseAuthorizationScope([]byte(`{"cidrs":["10.10.1.5"]}`)); err == nil {
		t.Fatal("parseAuthorizationScope accepted a bare IP in scope_snapshot")
	}
	if _, err := parseAuthorizationScope([]byte(`{"domains":["*.corp.example"]}`)); err == nil {
		t.Fatal("parseAuthorizationScope accepted a wildcard in scope_snapshot")
	}
}

func TestIntersectProxyScopes(t *testing.T) {
	snapshot := []ProxyScopeEntry{
		{Kind: "domain", Value: "corp.example"},
		{Kind: "cidr", Value: "10.0.0.0/8"},
	}
	company := []ProxyScopeEntry{
		{Kind: "domain", Value: "dc1.corp.example"},
		{Kind: "cidr", Value: "10.10.0.0/16"},
		{Kind: "cidr", Value: "192.168.0.0/16"},
	}
	got := intersectProxyScopes(snapshot, company)
	if len(got) != 2 {
		t.Fatalf("intersection = %+v, want domain + CIDR", got)
	}
	want := map[string]bool{"domain\x00dc1.corp.example": true, "cidr\x0010.10.0.0/16": true}
	for _, entry := range got {
		key := entry.Kind + "\x00" + entry.Value
		if !want[key] {
			t.Errorf("unexpected intersection entry %+v", entry)
		}
	}
}

func TestIntersectProxyScopesRejectsDisjointAndCrossKind(t *testing.T) {
	cases := [][2][]ProxyScopeEntry{
		{
			{{Kind: "cidr", Value: "10.0.0.0/8"}},
			{{Kind: "cidr", Value: "192.168.0.0/16"}},
		},
		{
			{{Kind: "domain", Value: "corp.example"}},
			{{Kind: "cidr", Value: "10.0.0.0/8"}},
		},
		{
			{{Kind: "domain", Value: "a.example"}},
			{{Kind: "domain", Value: "b.example"}},
		},
	}
	for _, pair := range cases {
		if got := intersectProxyScopes(pair[0], pair[1]); len(got) != 0 {
			t.Errorf("intersection = %+v, want empty", got)
		}
	}
}
