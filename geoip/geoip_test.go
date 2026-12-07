package geoip

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenWithoutDatabaseIsDisabled(t *testing.T) {
	resolver, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if resolver != nil {
		t.Fatal("resolver is non-nil without an MMDB")
	}
}

func TestDetectPathPrefersCountryOverCity(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "geoip")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	city := filepath.Join(dir, "GeoLite2-City.mmdb")
	country := filepath.Join(dir, "GeoLite2-Country.mmdb")
	for _, path := range []string{city, country} {
		if err := os.WriteFile(path, []byte("not a real mmdb"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got, want := detectPath(dataDir), country; got != want {
		t.Fatalf("detectPath = %q, want %q", got, want)
	}
}

func TestOpenConfiguredPathMissingFails(t *testing.T) {
	t.Setenv("SUNCROW_GEOIP_DB", filepath.Join(t.TempDir(), "missing.mmdb"))
	if _, err := Open(t.TempDir()); err == nil {
		t.Fatal("Open accepted a missing SUNCROW_GEOIP_DB file")
	}
}

func TestNilResolverIsInert(t *testing.T) {
	var resolver *Resolver
	if got := resolver.CountryCode("198.51.100.1"); got != "" {
		t.Fatalf("CountryCode = %q, want empty", got)
	}
	if got := resolver.Path(); got != "" {
		t.Fatalf("Path = %q, want empty", got)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
