package db

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestInputKindMatchesDomain(t *testing.T) {
	cases := []struct {
		kind, key string
		want      bool
	}{
		{"root_domain", "example.com", true},
		{"subdomain", "api.example.com", true},
		{"service", "https://api.example.com/login", false},
		{"ip", "198.51.100.10", false},
		{"subdomain", "198.51.100.10", false},
		{"subdomain", "https://example.com", false},
	}
	for _, tc := range cases {
		if got := inputKindMatches("domain", tc.kind, tc.key); got != tc.want {
			t.Errorf("inputKindMatches(domain, %q, %q) = %v, want %v", tc.kind, tc.key, got, tc.want)
		}
	}
}

func TestScopeTargetsDomainMergesRootsAndSubdomains(t *testing.T) {
	scope := scan.Scope{
		RootDomains: []string{"example.com"},
		Subdomains:  []string{"api.example.com"},
		IPs:         []string{"198.51.100.10"},
		URLs:        []string{"https://app.example.com"},
	}
	got := scopeTargets(scope, "domain")
	if len(got) != 2 || got[0] != "example.com" || got[1] != "api.example.com" {
		t.Fatalf("scopeTargets(domain) = %v", got)
	}
}

func TestCandidatePolicyFromWorkItemParams(t *testing.T) {
	category, redact := candidatePolicy([]byte(`{"candidate_category":"secret","redact":true}`))
	if category != "secret" || !redact {
		t.Fatalf("policy = %q %v", category, redact)
	}
	category, redact = candidatePolicy([]byte(`{}`))
	if category != "vulnerability" || redact {
		t.Fatalf("default policy = %q %v", category, redact)
	}
	category, redact = candidatePolicy([]byte(`{"candidate_category":"made-up","redact":false}`))
	if category != "vulnerability" || redact {
		t.Fatalf("unknown category policy = %q %v", category, redact)
	}
}
