package db

import (
	"os"
	"strings"
	"testing"
)

func TestScanDiscoveryConfigSealedAndMasked(t *testing.T) {
	if os.Getenv("SUNCROW_SECRET_KEY") == "" {
		t.Setenv("SUNCROW_SECRET_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	}
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()

	const secret = "test-shodan-secret-value"
	cfg, err := store.SaveScanDiscoveryConfig(ScanDiscoverySubfinder, true, map[string][]string{
		"shodan": {secret},
		"fofa":   {"user@example.com:test-fofa-key"},
	}, "tester")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !cfg.Enabled || !cfg.Configured() || len(cfg.Providers["shodan"]) != 1 {
		t.Fatalf("unexpected saved config: %+v", cfg)
	}

	var raw string
	if err := d.QueryRow(`SELECT config::text FROM scan_discovery_configs WHERE name=$1`, ScanDiscoverySubfinder).Scan(&raw); err != nil {
		t.Fatalf("read raw: %v", err)
	}
	if !isSealed(colScanDiscoveryConfig, raw) || strings.Contains(raw, secret) {
		t.Fatalf("provider config must be sealed at rest: %s", raw)
	}

	loaded, err := store.GetScanDiscoveryConfig(ScanDiscoverySubfinder)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got := loaded.Providers["shodan"]; len(got) != 1 || got[0] != secret {
		t.Fatalf("decrypted values = %v", got)
	}
	list := loaded.ProviderList()
	if len(list) != 2 || list[0].Name != "fofa" || list[1].Name != "shodan" {
		t.Fatalf("provider list must be sorted and masked: %+v", list)
	}
	if _, err := store.SaveScanDiscoveryConfig(ScanDiscoverySubfinder, false, loaded.Providers, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	providers, err := store.EnabledScanDiscoveryProviders(ScanDiscoverySubfinder)
	if err != nil {
		t.Fatalf("enabled providers: %v", err)
	}
	if len(providers) != 0 {
		t.Fatalf("disabled config must yield no providers: %v", providers)
	}
}

func TestScanDiscoveryRejectsUnknownProviderAndControlChars(t *testing.T) {
	if _, err := NormalizeScanDiscoveryProviders(map[string][]string{"nope": {"x"}}); err == nil {
		t.Fatal("unknown provider must be rejected")
	}
	if _, err := NormalizeScanDiscoveryProviders(map[string][]string{"shodan": {"bad\nvalue"}}); err == nil {
		t.Fatal("control characters must be rejected")
	}
	if _, err := NormalizeScanDiscoveryProviders(map[string][]string{"shodan": {strings.Repeat("x", 2048)}}); err == nil {
		t.Fatal("oversized values must be rejected")
	}
}
