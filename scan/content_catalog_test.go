package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestBuiltinContentCatalogIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range BuiltinContentCatalog() {
		if item.ID == "" || item.Name == "" || item.Kind == "" {
			t.Fatalf("incomplete catalog item: %+v", item)
		}
		if seen[item.ID] {
			t.Fatalf("duplicate catalog id %q", item.ID)
		}
		seen[item.ID] = true
		if item.Entries <= 0 || item.Version == "" || item.Source == "" || item.License == "" {
			t.Fatalf("incomplete catalog metadata: %+v", item)
		}
		if item.Kind != "wordlist" && item.Kind != "nuclei_template" {
			t.Fatalf("unknown catalog kind %q", item.Kind)
		}
	}
}

func TestBuiltinWordlistsAreScannerReady(t *testing.T) {
	cases := []struct {
		id   string
		file string
	}{
		{id: "subdomains-small", file: "wordlists/subdomains.txt"},
		{id: "directories-small", file: "wordlists/common.txt"},
	}
	catalog := map[string]BuiltinContentItem{}
	for _, item := range BuiltinContentCatalog() {
		catalog[item.ID] = item
	}
	for _, tc := range cases {
		item, ok := catalog[tc.id]
		if !ok {
			t.Fatalf("catalog item %q is missing", tc.id)
		}
		raw, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		normalized := NormalizeWordlist(raw)
		entries := strings.Split(strings.TrimSuffix(string(normalized), "\n"), "\n")
		if len(entries) == 1 && entries[0] == "" {
			entries = nil
		}
		if len(entries) != int(item.Entries) {
			t.Fatalf("%s has %d entries, catalog says %d", tc.file, len(entries), item.Entries)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != item.SHA256 {
			t.Fatalf("%s sha256 = %s, want %s", tc.file, got, item.SHA256)
		}
		seen := map[string]bool{}
		for _, entry := range entries {
			if strings.TrimSpace(entry) != entry {
				t.Fatalf("%s contains untrimmed entry %q", tc.file, entry)
			}
			if strings.HasPrefix(entry, "#") {
				t.Fatalf("%s contains scanner-visible comment %q", tc.file, entry)
			}
			if seen[entry] {
				t.Fatalf("%s contains duplicate entry %q", tc.file, entry)
			}
			seen[entry] = true
		}
	}
}
