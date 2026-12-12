package collector

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	IndexSchema      = "suncrow.collector-index/v1"
	RevocationSchema = "suncrow.collector-revocations/v1"
)

var (
	ErrInvalidIndex      = errors.New("invalid collection plugin index")
	ErrInvalidRevocation = errors.New("invalid collection plugin revocation list")
)

// IndexDocument is a signed catalog of collector manifests. The publisher
// signature covers the canonical document, including every manifest; each
// manifest may additionally carry its own author signature.
type IndexDocument struct {
	Schema      string       `json:"schema"`
	Name        string       `json:"name,omitempty"`
	GeneratedAt string       `json:"generated_at,omitempty"`
	Entries     []IndexEntry `json:"entries"`
	Signature   string       `json:"signature,omitempty"`
	KeyID       string       `json:"key_id,omitempty"`
}

type IndexEntry struct {
	Manifest  Manifest `json:"manifest"`
	Signature string   `json:"signature,omitempty"`
	KeyID     string   `json:"key_id,omitempty"`
}

// RevocationDocument is a signed list of collector versions that must not run.
// A revocation may target one exact manifest digest, one version, or every
// version of a slug.
type RevocationDocument struct {
	Schema      string       `json:"schema"`
	GeneratedAt string       `json:"generated_at,omitempty"`
	Revocations []Revocation `json:"revocations"`
	Signature   string       `json:"signature,omitempty"`
	KeyID       string       `json:"key_id,omitempty"`
}

type Revocation struct {
	Slug           string `json:"slug"`
	Version        string `json:"version,omitempty"`
	ManifestSHA256 string `json:"manifest_sha256,omitempty"`
	Reason         string `json:"reason"`
	Severity       string `json:"severity,omitempty"`
}

func (d *IndexDocument) Normalize() {
	d.Schema = strings.TrimSpace(d.Schema)
	d.Name = strings.TrimSpace(d.Name)
	d.GeneratedAt = strings.TrimSpace(d.GeneratedAt)
	d.Signature = strings.TrimSpace(d.Signature)
	d.KeyID = strings.TrimSpace(d.KeyID)
	for i := range d.Entries {
		d.Entries[i].Manifest.Normalize()
		d.Entries[i].Signature = strings.TrimSpace(d.Entries[i].Signature)
		d.Entries[i].KeyID = strings.TrimSpace(d.Entries[i].KeyID)
	}
	sort.Slice(d.Entries, func(i, j int) bool {
		a, b := d.Entries[i], d.Entries[j]
		if a.Manifest.Slug != b.Manifest.Slug {
			return a.Manifest.Slug < b.Manifest.Slug
		}
		if a.Manifest.Version != b.Manifest.Version {
			return a.Manifest.Version < b.Manifest.Version
		}
		return a.ManifestSHA256() < b.ManifestSHA256()
	})
}

func (e IndexEntry) ManifestSHA256() string {
	digest, _ := e.Manifest.SHA256()
	return digest
}

func (d IndexDocument) CanonicalJSON() ([]byte, error) {
	copy := d
	copy.Signature = ""
	copy.KeyID = ""
	copy.Normalize()
	return json.Marshal(copy)
}

func (d IndexDocument) Validate() error {
	d.Normalize()
	if d.Schema != IndexSchema {
		return fmt.Errorf("%w: schema must be %s", ErrInvalidIndex, IndexSchema)
	}
	if len(d.Name) > 120 {
		return fmt.Errorf("%w: name is too long", ErrInvalidIndex)
	}
	if len(d.Entries) == 0 {
		return fmt.Errorf("%w: entries is empty", ErrInvalidIndex)
	}
	if len(d.Entries) > 512 {
		return fmt.Errorf("%w: at most 512 entries are supported", ErrInvalidIndex)
	}
	seen := map[string]bool{}
	for i, entry := range d.Entries {
		if err := entry.Manifest.Validate(); err != nil {
			return fmt.Errorf("%w: entry %d: %v", ErrInvalidIndex, i, err)
		}
		key := entry.Manifest.Slug + "@" + entry.Manifest.Version
		if seen[key] {
			return fmt.Errorf("%w: duplicate entry %s", ErrInvalidIndex, key)
		}
		seen[key] = true
		if len(entry.Signature) > 4096 || len(entry.KeyID) > 64 {
			return fmt.Errorf("%w: entry %s has oversized signature metadata", ErrInvalidIndex, key)
		}
	}
	return nil
}

// Verify checks the publisher signature over the canonical document.
func (d IndexDocument) Verify(publicKeyB64 string) error {
	raw, err := d.CanonicalJSON()
	if err != nil {
		return err
	}
	if err := verifyRaw(raw, d.Signature, publicKeyB64); err != nil {
		return fmt.Errorf("%w: index signature: %v", ErrInvalidSignature, err)
	}
	return nil
}

func (d *RevocationDocument) Normalize() {
	d.Schema = strings.TrimSpace(d.Schema)
	d.GeneratedAt = strings.TrimSpace(d.GeneratedAt)
	d.Signature = strings.TrimSpace(d.Signature)
	d.KeyID = strings.TrimSpace(d.KeyID)
	for i := range d.Revocations {
		r := &d.Revocations[i]
		r.Slug = strings.ToLower(strings.TrimSpace(r.Slug))
		r.Version = strings.TrimSpace(r.Version)
		r.ManifestSHA256 = strings.ToLower(strings.TrimSpace(r.ManifestSHA256))
		r.Reason = strings.TrimSpace(r.Reason)
		r.Severity = strings.ToLower(strings.TrimSpace(r.Severity))
		if r.Severity == "" {
			r.Severity = "high"
		}
	}
	sort.Slice(d.Revocations, func(i, j int) bool {
		a, b := d.Revocations[i], d.Revocations[j]
		if a.Slug != b.Slug {
			return a.Slug < b.Slug
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.ManifestSHA256 < b.ManifestSHA256
	})
}

func (d RevocationDocument) CanonicalJSON() ([]byte, error) {
	copy := d
	copy.Signature = ""
	copy.KeyID = ""
	copy.Normalize()
	return json.Marshal(copy)
}

func (d RevocationDocument) Validate() error {
	d.Normalize()
	if d.Schema != RevocationSchema {
		return fmt.Errorf("%w: schema must be %s", ErrInvalidRevocation, RevocationSchema)
	}
	if len(d.Revocations) > 10000 {
		return fmt.Errorf("%w: at most 10000 revocations are supported", ErrInvalidRevocation)
	}
	seen := map[string]bool{}
	for i, r := range d.Revocations {
		if !ValidSlug(r.Slug) {
			return fmt.Errorf("%w: revocation %d has an invalid slug", ErrInvalidRevocation, i)
		}
		if len(r.Version) > 64 || len(r.ManifestSHA256) > 64 || len(r.Reason) == 0 || len(r.Reason) > 500 {
			return fmt.Errorf("%w: revocation %d has invalid fields", ErrInvalidRevocation, i)
		}
		if r.Version == "" && r.ManifestSHA256 == "" {
			return fmt.Errorf("%w: revocation %d must target a version or manifest digest", ErrInvalidRevocation, i)
		}
		if r.ManifestSHA256 != "" {
			if len(r.ManifestSHA256) != 64 {
				return fmt.Errorf("%w: revocation %d digest must be 64 hex characters", ErrInvalidRevocation, i)
			}
			if _, err := hex.DecodeString(r.ManifestSHA256); err != nil {
				return fmt.Errorf("%w: revocation %d digest is not hex", ErrInvalidRevocation, i)
			}
		}
		switch r.Severity {
		case "low", "medium", "high", "critical":
		default:
			return fmt.Errorf("%w: revocation %d has invalid severity", ErrInvalidRevocation, i)
		}
		key := r.Slug + "\x00" + r.Version + "\x00" + r.ManifestSHA256
		if seen[key] {
			return fmt.Errorf("%w: duplicate revocation for %s", ErrInvalidRevocation, r.Slug)
		}
		seen[key] = true
	}
	return nil
}

func (d RevocationDocument) Verify(publicKeyB64 string) error {
	raw, err := d.CanonicalJSON()
	if err != nil {
		return err
	}
	if err := verifyRaw(raw, d.Signature, publicKeyB64); err != nil {
		return fmt.Errorf("%w: revocation signature: %v", ErrInvalidSignature, err)
	}
	return nil
}

func (r Revocation) Matches(slug, version, manifestSHA256 string) bool {
	if strings.ToLower(strings.TrimSpace(r.Slug)) != strings.ToLower(strings.TrimSpace(slug)) {
		return false
	}
	if r.Version != "" && r.Version != version {
		return false
	}
	if r.ManifestSHA256 != "" && !strings.EqualFold(r.ManifestSHA256, manifestSHA256) {
		return false
	}
	return true
}

func ValidSlug(slug string) bool {
	return slugPattern.MatchString(strings.ToLower(strings.TrimSpace(slug)))
}

func verifyRaw(raw []byte, signatureB64, publicKeyB64 string) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signatureB64))
	if err != nil {
		return errors.New("signature is not valid base64")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKeyB64))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("public key is not a valid Ed25519 key")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), raw, sig) {
		return ErrInvalidSignature
	}
	return nil
}
