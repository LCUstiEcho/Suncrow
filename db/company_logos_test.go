package db

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCompanyLogoOverridesAndAutoFallback(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	cs := d.Companies()

	name := fmt.Sprintf("Logo Test %d", time.Now().UnixNano())
	id, created, err := cs.UpsertCompany(name, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupCompany(d, id)
	if !created {
		t.Fatal("company was not created")
	}

	load := func() *Company {
		t.Helper()
		company, err := cs.GetCompany(id)
		if err != nil || company == nil {
			t.Fatalf("GetCompany: %v", err)
		}
		if err := cs.EnrichCompanyLogo(company); err != nil {
			t.Fatalf("EnrichCompanyLogo: %v", err)
		}
		return company
	}

	company := load()
	if company.LogoSource != "default" || company.LogoURL != "" {
		t.Fatalf("fresh company logo = %q / %q, want default", company.LogoSource, company.LogoURL)
	}

	if err := cs.SetCompanyLogoURL(id, "https://example.com/logo.png"); err != nil {
		t.Fatal(err)
	}
	company = load()
	if company.LogoSource != "custom" || !strings.Contains(company.LogoURL, "/api/companies/") {
		t.Fatalf("URL logo = %q / %q, want custom display URL", company.LogoSource, company.LogoURL)
	}

	blobBytes := []byte("\x89PNG\r\n\x1a\ncustom")
	if err := cs.SetCompanyLogoBlob(id, "image/png", blobBytes); err != nil {
		t.Fatal(err)
	}
	blob, err := cs.GetCompanyLogoBlob(id)
	if err != nil || blob == nil {
		t.Fatalf("GetCompanyLogoBlob: %v", err)
	}
	if blob.ContentType != "image/png" || !bytes.Equal(blob.Data, blobBytes) {
		t.Fatalf("uploaded logo = %q %q", blob.ContentType, blob.Data)
	}

	if err := cs.ResetCompanyLogo(id); err != nil {
		t.Fatal(err)
	}
	blob, err = cs.GetCompanyLogoBlob(id)
	if err != nil || blob != nil {
		t.Fatalf("logo blob after reset = %#v, %v", blob, err)
	}

	added, _, invalid, errs := cs.AddScopeInputs(id, []ScopeInput{{Kind: "domain", Value: "example.com"}}, "test", true)
	if added != 1 || invalid != 0 || len(errs) != 0 {
		t.Fatalf("AddScopeInputs = added %d invalid %d errors %v", added, invalid, errs)
	}
	auto, err := cs.AutoCompanyLogoURL(id)
	if err != nil {
		t.Fatal(err)
	}
	if auto != "https://example.com/favicon.ico" {
		t.Fatalf("auto logo = %q", auto)
	}
	company = load()
	if company.LogoSource != "auto" || company.LogoURL == "" {
		t.Fatalf("auto company logo = %q / %q", company.LogoSource, company.LogoURL)
	}
}
