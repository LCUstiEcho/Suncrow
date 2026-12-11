package link

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The legacy agent carries a copy of the wire protocol so it can build with
// Go 1.20 without importing the modern module (which requires a newer
// toolchain). Keep the copy byte-for-byte identical and fail loudly when the
// upstream package changes without a matching update here.
func TestMatchesUpstreamLinkPackage(t *testing.T) {
	upstream := filepath.Join("..", "..", "..", "link")
	entries, err := os.ReadDir(upstream)
	if err != nil {
		t.Fatalf("read upstream link package: %v", err)
	}
	seen := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		seen++
		want, err := os.ReadFile(filepath.Join(upstream, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		got, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("legacy copy is missing %s: %v", name, err)
		}
		// gofmt output can differ slightly between toolchains (alignment only),
		// so compare normalized sources rather than raw bytes.
		want, err = format.Source(want)
		if err != nil {
			t.Fatalf("format upstream %s: %v", name, err)
		}
		got, err = format.Source(got)
		if err != nil {
			t.Fatalf("format legacy %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from the upstream link package; update both copies together", name)
		}
	}
	if seen == 0 {
		t.Fatal("no upstream link sources found")
	}
}
