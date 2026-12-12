package db

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestEnsureBuiltinProfilesSeedsLibrary(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.ListScanProfiles()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"web-baseline":                   false,
		"web-deep":                       false,
		"web-dir":                        false,
		"web-dir-balanced":               false,
		"web-spa":                        false,
		"web-api":                        false,
		"web-browser":                    false,
		"port-surface":                   false,
		"port-surface-1000":              false,
		"port-surface-rustscan":          false,
		"full-port-surface":              false,
		"domain-sweep":                   false,
		"subdomain-bruteforce":           false,
		"subdomain-bruteforce-balanced":  false,
		"domain-full-discovery":          false,
		"domain-full-discovery-balanced": false,
		"http-screenshot":                false,
		"full-surface":                   false,
		"web-full":                       false,
		"web-secrets":                    false,
		"service-fast":                   false,
		"port-deep":                      false,
		"port-nse":                       false,
		"udp-surface":                    false,
	}
	for _, profile := range profiles {
		seen, ok := want[profile.Name]
		if !ok || seen {
			continue
		}
		want[profile.Name] = true
		var def scan.ProfileDefinition
		if err := json.Unmarshal(profile.Definition, &def); err != nil {
			t.Fatalf("%s: decode definition: %v", profile.Name, err)
		}
		if err := def.Validate(); err != nil {
			t.Errorf("%s: invalid definition: %v", profile.Name, err)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing built-in profile %q", name)
		}
	}
}

func TestEnsureEnginePacksReplacesSupersededDigest(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	digestA := "sha256:" + strings.Repeat("a", 64)
	digestB := "sha256:" + strings.Repeat("b", 64)
	if err := store.EnsureEnginePacks(ScanEngineConfig{Image: "img:a", Digest: digestA, AllowUnpinned: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureEnginePacks(ScanEngineConfig{Image: "img:b", Digest: digestB, AllowUnpinned: true}); err != nil {
		t.Fatal(err)
	}
	version := scan.EngineVersion("httpx")
	var count int
	if err := d.DB.QueryRow(`SELECT count(*) FROM scan_engine_packs WHERE engine='httpx' AND version=$1`, version).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected one retained pack for httpx %s, got %d", version, count)
	}
	var digest string
	if err := d.DB.QueryRow(`SELECT image_digest FROM scan_engine_packs WHERE engine='httpx' AND version=$1`, version).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	if digest != digestB {
		t.Fatalf("expected current digest %q, got %q", digestB, digest)
	}
}
