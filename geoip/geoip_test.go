package geoip

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestDetectPathFollowsManifestSource(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "geoip")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbip := filepath.Join(dir, "dbip-country-lite.mmdb")
	maxmind := filepath.Join(dir, "GeoLite2-Country.mmdb")
	for _, path := range []string{dbip, maxmind} {
		if err := os.WriteFile(path, []byte("not a real mmdb"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(dbip, old, old); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(dataDir, Manifest{Source: SourceDBIP, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := detectPath(dataDir); got != dbip {
		t.Fatalf("detectPath = %q, want manifest source %q", got, dbip)
	}

	if err := WriteManifest(dataDir, Manifest{Source: SourceMaxMind, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := detectPath(dataDir); got != maxmind {
		t.Fatalf("detectPath = %q, want manifest source %q", got, maxmind)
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

func TestNormalizeSource(t *testing.T) {
	cases := map[string]string{
		"":           SourceDBIP,
		"dbip":       SourceDBIP,
		"DB-IP Lite": SourceDBIP,
		"maxmind":    SourceMaxMind,
		"GeoLite2":   SourceMaxMind,
	}
	for in, want := range cases {
		got, err := NormalizeSource(in)
		if err != nil || got != want {
			t.Errorf("NormalizeSource(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeSource("nope"); err == nil {
		t.Fatal("NormalizeSource accepted an unknown provider")
	}
}

func TestNeedsUpdateAndManifest(t *testing.T) {
	dataDir := t.TempDir()
	if !NeedsUpdate(dataDir, SourceDBIP, time.Hour) {
		t.Fatal("missing database must need an update")
	}
	path := DataDirPath(dataDir, SourceDBIP)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	if NeedsUpdate(dataDir, SourceDBIP, time.Hour) {
		t.Fatal("fresh file must not need an update")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if !NeedsUpdate(dataDir, SourceDBIP, time.Hour) {
		t.Fatal("expired file must need an update")
	}
	m := Manifest{Source: SourceDBIP, FetchedAt: time.Now().Add(-48 * time.Hour), CheckedAt: time.Now()}
	if err := WriteManifest(dataDir, m); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadManifest(dataDir)
	if !ok || got.Source != SourceDBIP || got.FetchedAt.IsZero() {
		t.Fatalf("ReadManifest = %+v, %v", got, ok)
	}
	if NeedsUpdate(dataDir, SourceDBIP, time.Hour) {
		t.Fatal("a recent successful check must not trigger another download")
	}
	oldCheck := Manifest{Source: SourceDBIP, FetchedAt: old, CheckedAt: old}
	if err := WriteManifest(dataDir, oldCheck); err != nil {
		t.Fatal(err)
	}
	if !NeedsUpdate(dataDir, SourceDBIP, time.Hour) {
		t.Fatal("an expired check must trigger an update even when the file mtime is recent")
	}
	st := StatusForPath(dataDir, path)
	if !st.Configured || !st.ManifestOK || st.SizeBytes != 2048 || st.Source != SourceDBIP {
		t.Fatalf("StatusForPath = %+v", st)
	}
}
