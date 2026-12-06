package db

import (
	"encoding/json"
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
		"web-baseline": false,
		"web-deep":     false,
		"port-surface": false,
		"domain-sweep": false,
		"full-surface": false,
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
