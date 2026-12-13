package scan

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

type wordlistQualityMetrics struct {
	ID                string  `json:"id"`
	File              string  `json:"file"`
	RawEntries        int     `json:"raw_entries"`
	Entries           int     `json:"entries"`
	Comments          int     `json:"comments"`
	WhitespacePadded  int     `json:"whitespace_padded"`
	Duplicates        int     `json:"duplicates"`
	TooLong           int     `json:"too_long"`
	UnsafeDirectories int     `json:"unsafe_directories"`
	InvalidDNSLabels  int     `json:"invalid_dns_labels"`
	UsableRatio       float64 `json:"usable_ratio"`
	UniqueRatio       float64 `json:"unique_ratio"`
}

var dnsLabelQualityPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]{0,61}[a-z0-9])?$`)

// TestBuiltinWordlistQualityGate proves that the scanner-ready files shipped in
// the repository are not just correctly counted. It measures the properties
// that cause real scan noise: duplicates, comments, padded lines, invalid DNS
// labels and unsafe ffuf paths. The large SecLists profiles are downloaded into
// the engine image and are checked by the image build; these two curated files
// are the defaults operators use most often.
func TestBuiltinWordlistQualityGate(t *testing.T) {
	cases := []struct {
		id   string
		file string
		kind string
	}{
		{id: "subdomains-small", file: "wordlists/subdomains.txt", kind: "dns"},
		{id: "directories-small", file: "wordlists/common.txt", kind: "directory"},
	}

	catalog := map[string]BuiltinContentItem{}
	for _, item := range BuiltinContentCatalog() {
		catalog[item.ID] = item
	}

	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			metrics := measureWordlistQuality(tc.id, tc.file, tc.kind, raw)
			item, ok := catalog[tc.id]
			if !ok {
				t.Fatalf("catalog item %q is missing", tc.id)
			}
			if metrics.Entries != int(item.Entries) {
				t.Fatalf("entries=%d, catalog says %d", metrics.Entries, item.Entries)
			}
			t.Logf("wordlist quality: %s", formatWordlistQualityMetrics(metrics))

			if metrics.Entries < 200 {
				t.Fatalf("default wordlist has only %d entries", metrics.Entries)
			}
			if metrics.UsableRatio < 0.99 {
				t.Fatalf("usable ratio %.4f is below 0.9900", metrics.UsableRatio)
			}
			if metrics.UniqueRatio < 1 {
				t.Fatalf("unique ratio %.4f is below 1.0000 (%d duplicates)", metrics.UniqueRatio, metrics.Duplicates)
			}
			if metrics.Comments != 0 || metrics.WhitespacePadded != 0 {
				t.Fatalf("scanner-visible comments=%d padded=%d", metrics.Comments, metrics.WhitespacePadded)
			}
			if metrics.TooLong != 0 {
				t.Fatalf("%d entries exceed 255 bytes", metrics.TooLong)
			}
			if tc.kind == "dns" && metrics.InvalidDNSLabels != 0 {
				t.Fatalf("%d invalid DNS labels", metrics.InvalidDNSLabels)
			}
			if tc.kind == "directory" && metrics.UnsafeDirectories != 0 {
				t.Fatalf("%d unsafe directory entries", metrics.UnsafeDirectories)
			}
		})
	}
}

func measureWordlistQuality(id, file, kind string, raw []byte) wordlistQualityMetrics {
	metrics := wordlistQualityMetrics{ID: id, File: file}
	seen := map[string]bool{}
	normalized := NormalizeWordlist(raw)
	lines := strings.Split(strings.TrimSuffix(string(normalized), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	metrics.Entries = len(lines)

	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if trimmed == "" {
			continue
		}
		metrics.RawEntries++
		if strings.HasPrefix(trimmed, "#") {
			metrics.Comments++
			continue
		}
		if line != trimmed {
			metrics.WhitespacePadded++
		}
		if seen[trimmed] {
			metrics.Duplicates++
		}
		seen[trimmed] = true
	}

	for _, entry := range lines {
		if len(entry) > 255 {
			metrics.TooLong++
		}
		switch kind {
		case "dns":
			if len(entry) > 63 || !dnsLabelQualityPattern.MatchString(entry) {
				metrics.InvalidDNSLabels++
			}
		case "directory":
			if strings.HasPrefix(entry, "/") || strings.Contains(entry, "..") ||
				strings.ContainsAny(entry, "?#\\") || strings.ContainsAny(entry, " \t\r\n") {
				metrics.UnsafeDirectories++
			}
		}
	}

	usable := metrics.Entries
	if metrics.Entries+metrics.Comments+metrics.Duplicates+metrics.WhitespacePadded > 0 {
		usable = metrics.Entries + metrics.Comments + metrics.Duplicates + metrics.WhitespacePadded
	}
	metrics.UsableRatio = qualityRatio(metrics.Entries, usable)
	metrics.UniqueRatio = qualityRatio(metrics.Entries, metrics.Entries+metrics.Duplicates)
	return metrics
}

func qualityRatio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 1
	}
	return float64(numerator) / float64(denominator)
}

func formatWordlistQualityMetrics(metrics wordlistQualityMetrics) string {
	return fmt.Sprintf(
		"id=%s raw=%d entries=%d comments=%d padded=%d duplicates=%d too_long=%d unsafe_dirs=%d invalid_dns=%d usable=%.4f unique=%.4f",
		metrics.ID, metrics.RawEntries, metrics.Entries, metrics.Comments, metrics.WhitespacePadded,
		metrics.Duplicates, metrics.TooLong, metrics.UnsafeDirectories, metrics.InvalidDNSLabels,
		metrics.UsableRatio, metrics.UniqueRatio,
	)
}
