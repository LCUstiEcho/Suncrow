package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"
)

func TestValidateScanContent(t *testing.T) {
	validTemplate := "id: example\ninfo:\n  name: example\n  severity: info\n"
	for _, tc := range []struct {
		name     string
		kind     string
		filename string
		body     []byte
		ok       bool
	}{
		{"wordlist", "wordlist", "paths.txt", []byte("admin\napi\n"), true},
		{"wordlist blank lines", "wordlist", "paths.lst", []byte("\n admin \n\n"), true},
		{"wordlist empty", "wordlist", "paths.txt", []byte("\n \n"), false},
		{"wordlist extension", "wordlist", "paths.json", []byte("admin\n"), false},
		{"wordlist nul", "wordlist", "paths.txt", []byte("ad\x00min\n"), false},
		{"wordlist invalid utf8", "wordlist", "paths.txt", []byte{0xff, 0xfe}, false},
		{"template", "nuclei_template", "cve.yaml", []byte(validTemplate), true},
		{"template yml", "nuclei_template", "cve.yml", []byte(validTemplate), true},
		{"template missing info", "nuclei_template", "cve.yaml", []byte("id: x\n"), false},
		{"template extension", "nuclei_template", "cve.txt", []byte(validTemplate), false},
		{"unknown kind", "plugin", "x.txt", []byte("x"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateScanContent(tc.kind, tc.filename, tc.body)
			if tc.ok && err != nil {
				t.Fatalf("valid content rejected: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid content accepted")
			}
		})
	}
}

func TestValidateScanContentErrorNames(t *testing.T) {
	err := validateScanContent("wordlist", "paths.txt", nil)
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty error = %v", err)
	}
}

type scanZipEntry struct {
	name string
	body string
}

func buildScanContentZip(t *testing.T, entries []scanZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", e.name, err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatalf("write zip entry %s: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestPlanScanContentPackage(t *testing.T) {
	body := buildScanContentZip(t, []scanZipEntry{
		{"paths/admin.txt", "admin\nlogin\n"},
		{"nested/api.lst", "api\nv1\n"},
		{"../escape.txt", "evil\n"},
		{"/abs.txt", "evil\n"},
		{"__MACOSX/._admin.txt", "junk\n"},
		{"notes.md", "ignored\n"},
	})
	plan, err := planScanContentPackage("wordlist", "Paths Pack", "v1", "paths.zip", body)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Name != "paths-pack" || plan.Version != "v1" {
		t.Fatalf("package = %s@%s", plan.Name, plan.Version)
	}
	var names []string
	for _, item := range plan.Items {
		names = append(names, item.Name)
		if item.Filename != "admin.txt" && item.Filename != "api.lst" {
			t.Fatalf("unexpected filename %q", item.Filename)
		}
	}
	sort.Strings(names)
	want := []string{"paths-pack@v1/nested_api", "paths-pack@v1/paths_admin"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("items = %v, want %v", names, want)
	}
	if plan.Failed != 0 || len(plan.Errors) != 0 {
		t.Fatalf("failed=%d errors=%v", plan.Failed, plan.Errors)
	}
}

func TestPlanScanContentPackageRejectsInvalidEntries(t *testing.T) {
	body := buildScanContentZip(t, []scanZipEntry{
		{"bad.yaml", "not a template\n"},
		{"empty.txt", ""},
	})
	plan, err := planScanContentPackage("nuclei_template", "bad", "1", "bad.zip", body)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Items) != 0 || plan.Failed != 1 {
		t.Fatalf("items=%d failed=%d errors=%v", len(plan.Items), plan.Failed, plan.Errors)
	}
	if plan.Errors[0] == "" {
		t.Fatal("expected a validation error detail")
	}
}

func TestImportScanContentPackageEmptyArchive(t *testing.T) {
	// An archive with no supported entries is rejected before the store is used.
	_, err := importScanContentPackage(nil, "wordlist", "empty", "1", "empty.zip", buildScanContentZip(t, nil), "")
	if err == nil || !strings.Contains(err.Error(), "no supported") {
		t.Fatalf("empty package error = %v", err)
	}
}

func TestPlanScanContentPackageEntryLimit(t *testing.T) {
	entries := make([]scanZipEntry, scanContentPackageEntries+1)
	for i := range entries {
		entries[i] = scanZipEntry{name: fmt.Sprintf("file-%03d.txt", i), body: "x\n"}
	}
	_, err := planScanContentPackage("wordlist", "big", "1", "big.zip", buildScanContentZip(t, entries))
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("entry limit error = %v", err)
	}
}

func TestScanContentPackageItemNameBounds(t *testing.T) {
	long := strings.Repeat("a", 300) + "/" + strings.Repeat("b", 300) + ".txt"
	name := scanContentPackageItemName(strings.Repeat("p", 64), long)
	if len(name) > 160 {
		t.Fatalf("name length = %d", len(name))
	}
	if strings.ContainsAny(name, "\\ :") {
		t.Fatalf("unsafe name = %q", name)
	}
}
