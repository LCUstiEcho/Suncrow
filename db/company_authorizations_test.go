package db

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeAuthorizationScopeInput(t *testing.T) {
	scope, raw, err := normalizeAuthorizationScopeInput(AuthorizationScope{
		Domains: []string{"Corp.Example.", "corp.example", "*.lab.example"},
		CIDRs:   []string{"10.10.1.5", "10.10.0.0/16"},
	})
	if err == nil {
		t.Fatal("normalizeAuthorizationScopeInput accepted a wildcard domain")
	}
	scope, raw, err = normalizeAuthorizationScopeInput(AuthorizationScope{
		Domains: []string{"Corp.Example.", "corp.example"},
		CIDRs:   []string{"10.10.1.5/32", "10.10.0.0/16"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scope.Domains) != 1 || scope.Domains[0] != "corp.example" {
		t.Fatalf("domains = %+v", scope.Domains)
	}
	if len(scope.CIDRs) != 2 || scope.CIDRs[0] != "10.10.0.0/16" {
		t.Fatalf("cidrs = %+v", scope.CIDRs)
	}
	if !strings.Contains(string(raw), "10.10.1.5/32") {
		t.Fatalf("raw scope = %s, want the host prefix", raw)
	}
}

func TestNormalizeAuthorizationScopeInputRejectsBareCIDR(t *testing.T) {
	if _, _, err := normalizeAuthorizationScopeInput(AuthorizationScope{
		CIDRs: []string{"10.10.1.5"},
	}); err == nil {
		t.Fatal("normalizeAuthorizationScopeInput accepted a bare IP in a scope snapshot")
	}
}

func TestAuthorizationWindowValidation(t *testing.T) {
	now := time.Now()
	valid := func() *CompanyAuthorizationCreate {
		return &CompanyAuthorizationCreate{
			AuthorizedBy: "sec", AuthorizationRef: "SOW-1",
			StartsAt: now.Add(-time.Hour), EndsAt: now.Add(24 * time.Hour),
		}
	}
	if _, _, err := validateCompanyAuthorizationCreate(valid(), now); err != nil {
		t.Fatalf("valid window rejected: %v", err)
	}
	withAutoRef := valid()
	withAutoRef.AuthorizationRef = " "
	if _, _, err := validateCompanyAuthorizationCreate(withAutoRef, now); err != nil {
		t.Fatalf("missing reference must be allowed for auto generation: %v", err)
	}
	if ref := generateAuthorizationRef(now); !strings.HasPrefix(ref, "AUTH-") || len(ref) > maxAuthorizationRefRunes {
		t.Fatalf("generated reference = %q", ref)
	}
	cases := []struct {
		name string
		edit func(*CompanyAuthorizationCreate)
	}{
		{"too long ref", func(in *CompanyAuthorizationCreate) {
			in.AuthorizationRef = strings.Repeat("x", maxAuthorizationRefRunes+1)
		}},
		{"ends before starts", func(in *CompanyAuthorizationCreate) { in.EndsAt = in.StartsAt }},
		{"already ended", func(in *CompanyAuthorizationCreate) {
			in.StartsAt = now.Add(-48 * time.Hour)
			in.EndsAt = now.Add(-time.Hour)
		}},
		{"too long", func(in *CompanyAuthorizationCreate) { in.EndsAt = in.StartsAt.Add(4 * 365 * 24 * time.Hour) }},
	}
	for _, tc := range cases {
		in := valid()
		tc.edit(in)
		if _, _, err := validateCompanyAuthorizationCreate(in, now); err == nil {
			t.Errorf("%s: validation accepted an invalid window", tc.name)
		}
	}
}
