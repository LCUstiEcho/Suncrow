package scan

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
)

func TestContentSourceIndexVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := ContentSourceIndex{
		Schema: ContentSourceIndexSchema,
		Name:   "Internal packages",
		Entries: []ContentSourceIndexEntry{{
			Slug: "raft-directories", Name: "RAFT directories", Kind: "wordlist",
			Version: "2026.12", PackageURL: "https://content.example/raft.zip",
			PackageSHA256: strings.Repeat("a", 64), SizeBytes: 1024,
			License: "MIT", SourceURL: "https://example.com/source",
		}},
		KeyID: "test-key",
	}
	doc.Normalize()
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
	canonical, err := doc.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	doc.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, canonical))
	publicKey := base64.StdEncoding.EncodeToString(pub)
	if err := doc.Verify(publicKey); err != nil {
		t.Fatalf("verify: %v", err)
	}
	doc.Entries[0].Version = "2026.13"
	if err := doc.Verify(publicKey); err == nil {
		t.Fatal("tampered index passed signature verification")
	}
}

func TestContentSourceIndexValidation(t *testing.T) {
	valid := ContentSourceIndex{
		Schema: ContentSourceIndexSchema,
		Entries: []ContentSourceIndexEntry{{
			Slug: "templates", Name: "Templates", Kind: "nuclei_template",
			Version: "1", PackageURL: "https://content.example/templates.zip",
			PackageSHA256: strings.Repeat("b", 64), License: "MIT",
		}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid index rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ContentSourceIndex){
		"schema":    func(d *ContentSourceIndex) { d.Schema = "other" },
		"duplicate": func(d *ContentSourceIndex) { d.Entries = append(d.Entries, d.Entries[0]) },
		"slug":      func(d *ContentSourceIndex) { d.Entries[0].Slug = "Bad Slug" },
		"kind":      func(d *ContentSourceIndex) { d.Entries[0].Kind = "shell" },
		"digest":    func(d *ContentSourceIndex) { d.Entries[0].PackageSHA256 = "nope" },
		"license":   func(d *ContentSourceIndex) { d.Entries[0].License = "" },
		"http":      func(d *ContentSourceIndex) { d.Entries[0].PackageURL = "file:///etc/passwd" },
	} {
		t.Run(name, func(t *testing.T) {
			doc := valid
			doc.Entries = append([]ContentSourceIndexEntry(nil), valid.Entries...)
			mutate(&doc)
			if err := doc.Validate(); err == nil {
				t.Fatal("invalid index accepted")
			}
		})
	}
	if err := ValidateContentSourceURL("http://content.example/index.json", false); err == nil {
		t.Fatal("HTTP URL accepted without allow_http")
	}
	if err := ValidateContentSourceURL("http://content.example/index.json", true); err != nil {
		t.Fatalf("HTTP URL rejected with allow_http: %v", err)
	}
}
