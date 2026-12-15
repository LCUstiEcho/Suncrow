package assetplane

import "testing"

func TestParseLDAPOptionsExtraDomainsAndGlobalCatalog(t *testing.T) {
	opts, err := ParseLDAPOptions(SourceRuntime{
		Config: map[string]any{
			"url":                "ldaps://dc.lab.test",
			"base_dn":            "DC=lab,DC=test",
			"use_global_catalog": true,
			"domains": []any{
				"eu.lab.test",
				map[string]any{"base_dn": "DC=west,DC=lab,DC=test", "fqdn": "west.lab.test"},
			},
			"extra_domains": []string{"eu.lab.test"},
		},
		Credentials: map[string]string{
			"bind_dn":  "CN=svc,DC=lab,DC=test",
			"password": "test-password",
		},
	})
	if err != nil {
		t.Fatalf("ParseLDAPOptions: %v", err)
	}
	if opts.URL != "ldaps://dc.lab.test:3269" || !opts.GlobalCatalog {
		t.Fatalf("unexpected global catalog options: %+v", opts)
	}
	if len(opts.ExtraDomains) != 2 {
		t.Fatalf("extra domains = %+v, want 2 deduplicated entries", opts.ExtraDomains)
	}
	if opts.ExtraDomains[0].FQDN != "eu.lab.test" || opts.ExtraDomains[0].BaseDN != "DC=eu,DC=lab,DC=test" ||
		opts.ExtraDomains[0].URL != "ldaps://dc.lab.test:3269" {
		t.Fatalf("unexpected first extra domain: %+v", opts.ExtraDomains[0])
	}
	if opts.ExtraDomains[1].FQDN != "west.lab.test" || opts.ExtraDomains[1].BaseDN != "DC=west,DC=lab,DC=test" {
		t.Fatalf("unexpected second extra domain: %+v", opts.ExtraDomains[1])
	}
}

func TestAssignADCSDomainsUsesEvidenceAndForestRoot(t *testing.T) {
	domains := map[string]bool{
		"corp.test":    true,
		"eu.corp.test": true,
	}
	authorities := []ADCSAuthority{
		{Key: "child-ca", DNSHostName: "ca01.eu.corp.test"},
		{Key: "root-ca", DNSHostName: "ca01.corp.test"},
		{Key: "unknown-ca", DNSHostName: "ca01.uncollected.test"},
		{Key: "no-dns", DNSHostName: ""},
	}
	templates := []ADCSTemplate{
		{Key: "user"},
		{Key: "machine"},
	}
	assignADCSDomains(authorities, templates, domains, "corp.test", "eu.corp.test")
	if authorities[0].DomainFQDN != "eu.corp.test" ||
		authorities[1].DomainFQDN != "corp.test" ||
		authorities[2].DomainFQDN != "corp.test" ||
		authorities[3].DomainFQDN != "corp.test" {
		t.Fatalf("unexpected authority domains: %+v", authorities)
	}
	for _, template := range templates {
		if template.DomainFQDN != "corp.test" {
			t.Fatalf("template %s domain = %q, want forest root", template.Key, template.DomainFQDN)
		}
	}
}
