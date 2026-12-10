package server

import (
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
