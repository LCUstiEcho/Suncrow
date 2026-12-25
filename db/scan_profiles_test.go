package db

import (
	"encoding/json"
	"io/fs"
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
		"full-coverage":                  false,
		"full-coverage-deep":             false,
		"full-coverage-rustscan":         false,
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

func TestFullCoverageProfilesUseAllEngineCapabilities(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}

	baseEngines := []string{
		"subfinder", "dnsx", "httpx", "urls", "katana", "rad", "ffuf",
		"nmap", "fingerprintx", "nuclei", "trufflehog",
	}
	for _, tc := range []struct {
		name      string
		portTool  string
		deepCheck func(*testing.T, scan.ProfileDefinition)
	}{
		{name: "full-coverage", portTool: "naabu"},
		{name: "full-coverage-deep", portTool: "naabu", deepCheck: func(t *testing.T, def scan.ProfileDefinition) {
			stages := scanStagesByID(def)
			if got := stages["bruteforce"].Params[scan.ParamWordlistProfile]; got != scan.WordlistProfileBalanced {
				t.Fatalf("deep dnsx wordlist_profile = %v, want balanced", got)
			}
			if got := stages["directories"].Params[scan.ParamWordlistProfile]; got != scan.WordlistProfileBalanced {
				t.Fatalf("deep ffuf wordlist_profile = %v, want balanced", got)
			}
			if got := stages["crawl"].Params["headless"]; got != true {
				t.Fatalf("deep crawl headless = %v, want true", got)
			}
		}},
		{name: "full-coverage-rustscan", portTool: "rustscan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def := latestScanProfileDefinition(t, store, tc.name)
			if err := def.Validate(); err != nil {
				t.Fatalf("definition invalid: %v", err)
			}
			wantEngines := map[string]bool{tc.portTool: true}
			for _, engine := range baseEngines {
				wantEngines[engine] = true
			}
			gotEngines := map[string]bool{}
			for _, stage := range def.Stages {
				gotEngines[stage.Engine] = true
			}
			for engine := range wantEngines {
				if !gotEngines[engine] {
					t.Errorf("missing engine %q", engine)
				}
			}
			if len(gotEngines) != len(wantEngines) {
				t.Errorf("engine count = %d, want %d: %v", len(gotEngines), len(wantEngines), gotEngines)
			}
			stages := scanStagesByID(def)
			for _, id := range []string{"crawl", "secrets", "secret-files"} {
				if !containsString(stages[id].DependsOn, "urls") {
					t.Errorf("stage %s depends_on = %v, want urls", id, stages[id].DependsOn)
				}
			}
			for _, id := range []string{"websites", "urls", "crawl", "browser", "directories"} {
				if !containsString(stages["vulnerability"].DependsOn, id) {
					t.Errorf("vulnerability depends_on = %v, want %s", stages["vulnerability"].DependsOn, id)
				}
			}
			if tc.deepCheck != nil {
				tc.deepCheck(t, def)
			}
		})
	}
}

func TestPassiveURLStagesFeedDownstreamProfiles(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		profile string
		stages  []string
	}{
		{profile: "web-full", stages: []string{"crawl", "secrets", "vulnerability"}},
		{profile: "web-secrets", stages: []string{"crawl", "secrets", "secret-files"}},
	} {
		def := latestScanProfileDefinition(t, store, tc.profile)
		stages := scanStagesByID(def)
		for _, stageID := range tc.stages {
			if !containsString(stages[stageID].DependsOn, "urls") {
				t.Errorf("%s stage %s depends_on = %v, want urls", tc.profile, stageID, stages[stageID].DependsOn)
			}
		}
	}
}

func TestFullCoverageMigrationWiresLegacyProfiles(t *testing.T) {
	d, err := Open(scratchDSN(t, "full_coverage_0172"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	legacyWebFull := `{"version":1,"stages":[
{"id":"discovery","stage":"discovery","engine":"subfinder","input":"root_domain"},
{"id":"websites","stage":"websites","engine":"httpx","input":"subdomain","depends_on":["discovery"]},
{"id":"urls","stage":"urls","engine":"urls","input":"domain"},
{"id":"takeover","stage":"takeover","engine":"nuclei","input":"subdomain","depends_on":["discovery"]},
{"id":"crawl","stage":"crawl","engine":"katana","input":"http_url","depends_on":["websites"]},
{"id":"secrets","stage":"secrets","engine":"nuclei","input":"http_url","depends_on":["crawl"]},
{"id":"vulnerability","stage":"vulnerability","engine":"nuclei","input":"http_url","depends_on":["websites","crawl"]}
]}`
	legacyWebSecrets := `{"version":1,"stages":[
{"id":"discovery","stage":"discovery","engine":"subfinder","input":"root_domain"},
{"id":"websites","stage":"websites","engine":"httpx","input":"subdomain","depends_on":["discovery"]},
{"id":"urls","stage":"urls","engine":"urls","input":"domain"},
{"id":"crawl","stage":"crawl","engine":"katana","input":"http_url","depends_on":["websites"]},
{"id":"secrets","stage":"secrets","engine":"nuclei","input":"http_url","depends_on":["crawl"]},
{"id":"secret-files","stage":"secrets","engine":"trufflehog","input":"http_url","depends_on":["crawl"]}
]}`
	for name, raw := range map[string]string{"web-full": legacyWebFull, "web-secrets": legacyWebSecrets} {
		if _, err := d.Exec(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1, 1, 'legacy', $2::jsonb, true)`, name, raw); err != nil {
			t.Fatal(err)
		}
	}

	migration, err := fs.ReadFile(migrationsFS(), "0172_scan_full_coverage_workflows.sql")
	if err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if _, err := d.Exec(string(migration)); err != nil {
			t.Fatalf("apply migration pass %d: %v", pass+1, err)
		}
	}

	store := d.Scans()
	for _, tc := range []struct {
		profile string
		stages  []string
	}{
		{profile: "web-full", stages: []string{"crawl", "secrets", "vulnerability"}},
		{profile: "web-secrets", stages: []string{"crawl", "secrets", "secret-files"}},
	} {
		def := latestScanProfileDefinition(t, store, tc.profile)
		stages := scanStagesByID(def)
		for _, stageID := range tc.stages {
			count := 0
			for _, dep := range stages[stageID].DependsOn {
				if dep == "urls" {
					count++
				}
			}
			if count != 1 {
				t.Errorf("%s stage %s has %d urls dependencies, want 1: %v", tc.profile, stageID, count, stages[stageID].DependsOn)
			}
		}
	}
}

func latestScanProfileDefinition(t *testing.T, store *ScanStore, name string) scan.ProfileDefinition {
	t.Helper()
	profiles, err := store.ListScanProfiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		if profile.Name != name {
			continue
		}
		var def scan.ProfileDefinition
		if err := json.Unmarshal(profile.Definition, &def); err != nil {
			t.Fatalf("%s: decode definition: %v", name, err)
		}
		return def
	}
	t.Fatalf("profile %q not found", name)
	return scan.ProfileDefinition{}
}

func scanStagesByID(def scan.ProfileDefinition) map[string]scan.StageDefinition {
	out := make(map[string]scan.StageDefinition, len(def.Stages))
	for _, stage := range def.Stages {
		out[stage.ID] = stage
	}
	return out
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
