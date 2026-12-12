package scan

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const ContentSourceIndexSchema = "suncrow.scan-content-index/v1"

var (
	ErrInvalidContentSourceIndex = errors.New("invalid scan content source index")
	contentSourceSlugPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// ContentSourceIndex is a signed catalog of immutable scan-content packages.
// It only carries data packages (wordlists and nuclei templates), never
// executable plugins or arbitrary commands.
type ContentSourceIndex struct {
	Schema      string                    `json:"schema"`
	Name        string                    `json:"name,omitempty"`
	GeneratedAt string                    `json:"generated_at,omitempty"`
	Entries     []ContentSourceIndexEntry `json:"entries"`
	Signature   string                    `json:"signature,omitempty"`
	KeyID       string                    `json:"key_id,omitempty"`
}

type ContentSourceIndexEntry struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Version       string `json:"version"`
	PackageURL    string `json:"package_url"`
	PackageSHA256 string `json:"package_sha256"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	License       string `json:"license"`
	SourceURL     string `json:"source_url,omitempty"`
	Description   string `json:"description,omitempty"`
}

func (d *ContentSourceIndex) Normalize() {
	d.Schema = strings.TrimSpace(d.Schema)
	d.Name = strings.TrimSpace(d.Name)
	d.GeneratedAt = strings.TrimSpace(d.GeneratedAt)
	d.Signature = strings.TrimSpace(d.Signature)
	d.KeyID = strings.TrimSpace(d.KeyID)
	for i := range d.Entries {
		e := &d.Entries[i]
		e.Slug = strings.ToLower(strings.TrimSpace(e.Slug))
		e.Name = strings.TrimSpace(e.Name)
		e.Kind = strings.TrimSpace(e.Kind)
		e.Version = strings.TrimSpace(e.Version)
		e.PackageURL = strings.TrimSpace(e.PackageURL)
		e.PackageSHA256 = strings.ToLower(strings.TrimSpace(e.PackageSHA256))
		e.License = strings.TrimSpace(e.License)
		e.SourceURL = strings.TrimSpace(e.SourceURL)
		e.Description = strings.TrimSpace(e.Description)
	}
	sort.Slice(d.Entries, func(i, j int) bool {
		a, b := d.Entries[i], d.Entries[j]
		if a.Slug != b.Slug {
			return a.Slug < b.Slug
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.PackageSHA256 < b.PackageSHA256
	})
}

func (d ContentSourceIndex) CanonicalJSON() ([]byte, error) {
	copy := d
	copy.Signature = ""
	copy.KeyID = ""
	copy.Normalize()
	return json.Marshal(copy)
}

func (d ContentSourceIndex) Validate() error {
	d.Normalize()
	if d.Schema != ContentSourceIndexSchema {
		return fmt.Errorf("%w: schema must be %s", ErrInvalidContentSourceIndex, ContentSourceIndexSchema)
	}
	if len(d.Name) > 120 || len(d.KeyID) > 64 {
		return fmt.Errorf("%w: metadata is too long", ErrInvalidContentSourceIndex)
	}
	if len(d.Entries) == 0 || len(d.Entries) > 256 {
		return fmt.Errorf("%w: entries must contain between 1 and 256 items", ErrInvalidContentSourceIndex)
	}
	seen := map[string]bool{}
	for i, entry := range d.Entries {
		if err := entry.validate(); err != nil {
			return fmt.Errorf("%w: entry %d: %v", ErrInvalidContentSourceIndex, i, err)
		}
		key := entry.Slug + "@" + entry.Version
		if seen[key] {
			return fmt.Errorf("%w: duplicate entry %s", ErrInvalidContentSourceIndex, key)
		}
		seen[key] = true
	}
	return nil
}

func (e ContentSourceIndexEntry) validate() error {
	if !contentSourceSlugPattern.MatchString(e.Slug) {
		return errors.New("slug must be lowercase and contain only letters, digits, dot, dash or underscore")
	}
	if e.Name == "" || len(e.Name) > 160 {
		return errors.New("name is required and must be at most 160 bytes")
	}
	switch e.Kind {
	case "wordlist", "nuclei_template":
	default:
		return errors.New("kind must be wordlist or nuclei_template")
	}
	if e.Version == "" || len(e.Version) > 64 {
		return errors.New("version is required and must be at most 64 bytes")
	}
	if err := ValidateContentSourceURL(e.PackageURL, true); err != nil {
		return fmt.Errorf("package_url: %w", err)
	}
	if len(e.PackageSHA256) != 64 {
		return errors.New("package_sha256 must be 64 hex characters")
	}
	if _, err := hex.DecodeString(e.PackageSHA256); err != nil {
		return errors.New("package_sha256 is not hex")
	}
	if e.SizeBytes < 0 || e.SizeBytes > 16<<20 {
		return errors.New("size_bytes must be between 0 and 16777216")
	}
	if e.License == "" || len(e.License) > 120 {
		return errors.New("license is required and must be at most 120 bytes")
	}
	if e.SourceURL != "" {
		if err := ValidateContentSourceURL(e.SourceURL, true); err != nil {
			return fmt.Errorf("source_url: %w", err)
		}
	}
	if len(e.Description) > 500 {
		return errors.New("description must be at most 500 bytes")
	}
	return nil
}

func ValidateContentSourceURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("must be an absolute URL without credentials or fragment")
	}
	if u.Scheme == "https" || (allowHTTP && u.Scheme == "http") {
		return nil
	}
	if u.Scheme == "http" {
		return errors.New("HTTP is disabled for this source")
	}
	return errors.New("URL scheme must be https")
}

func DecodeContentSourcePublicKey(raw string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: public key must be a base64 Ed25519 key", ErrInvalidContentSourceIndex)
	}
	return ed25519.PublicKey(key), nil
}

func (d ContentSourceIndex) Verify(publicKeyB64 string) error {
	key, err := DecodeContentSourcePublicKey(publicKeyB64)
	if err != nil {
		return err
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(d.Signature))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature must be a base64 Ed25519 signature", ErrInvalidContentSourceIndex)
	}
	canonical, err := d.CanonicalJSON()
	if err != nil {
		return err
	}
	if !ed25519.Verify(key, canonical, signature) {
		return fmt.Errorf("%w: signature verification failed", ErrInvalidContentSourceIndex)
	}
	return nil
}
