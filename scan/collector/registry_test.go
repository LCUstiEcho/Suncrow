package collector

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func registryTestManifest(slug, version string) Manifest {
	return Manifest{
		Schema:  Schema,
		Slug:    slug,
		Name:    slug,
		Version: version,
		Egress: Egress{
			AllowHosts: []string{"api.example.com"},
		},
		Action: Action{
			Type:        "http_json",
			URLTemplate: "https://api.example.com/search?q={target}",
			FieldMap:    map[string]string{"domain": "host"},
		},
	}
}

func signDocument(t *testing.T, raw []byte) (signature, publicKey string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)),
		base64.StdEncoding.EncodeToString(pub)
}

func TestIndexDocumentCanonicalAndVerify(t *testing.T) {
	doc := IndexDocument{
		Schema: IndexSchema,
		Name:   "test index",
		Entries: []IndexEntry{
			{Manifest: registryTestManifest("zeta", "1.0.0")},
			{Manifest: registryTestManifest("alpha", "1.0.0")},
		},
	}
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := doc.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	signature, publicKey := signDocument(t, raw)
	doc.Signature = signature
	doc.KeyID = "test-key"
	if err := doc.Verify(publicKey); err != nil {
		t.Fatal(err)
	}
	if doc.Entries[0].Manifest.Slug != "alpha" {
		t.Fatalf("entries were not sorted: %s", doc.Entries[0].Manifest.Slug)
	}

	tampered := doc
	tampered.Entries = append([]IndexEntry(nil), doc.Entries...)
	tampered.Entries[0].Manifest.Name = "changed"
	if err := tampered.Verify(publicKey); err == nil {
		t.Fatal("tampered index signature verified")
	}

	duplicate := IndexDocument{
		Schema: IndexSchema,
		Entries: []IndexEntry{
			{Manifest: registryTestManifest("alpha", "1.0.0")},
			{Manifest: registryTestManifest("alpha", "1.0.0")},
		},
	}
	if err := duplicate.Validate(); err == nil {
		t.Fatal("duplicate index entries were accepted")
	}
}

func TestRevocationDocumentVerifyAndMatches(t *testing.T) {
	doc := RevocationDocument{
		Schema: RevocationSchema,
		Revocations: []Revocation{
			{Slug: "example-feed", Version: "1.0.0", Reason: "compromised token", Severity: "critical"},
			{Slug: "other-feed", ManifestSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Reason: "bad mapping"},
		},
	}
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
	if !doc.Revocations[0].Matches("example-feed", "1.0.0", "anything") {
		t.Fatal("version revocation did not match")
	}
	if doc.Revocations[0].Matches("example-feed", "1.0.1", "anything") {
		t.Fatal("version revocation matched a different version")
	}
	if !doc.Revocations[1].Matches("other-feed", "9.9.9", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Fatal("digest revocation did not match")
	}
	if doc.Revocations[1].Matches("other-feed", "9.9.9", "bbbb") {
		t.Fatal("digest revocation matched a different digest")
	}

	invalid := RevocationDocument{
		Schema:      RevocationSchema,
		Revocations: []Revocation{{Slug: "example-feed", Reason: "no target"}},
	}
	if err := invalid.Validate(); err == nil {
		t.Fatal("revocation without version or digest was accepted")
	}
}
