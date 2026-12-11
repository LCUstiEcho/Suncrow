package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTargetsFiltersAndDedupes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.txt")
	body := strings.Join([]string{
		"https://app.example.com/a.js",
		"ftp://app.example.com/skip",
		"https://app.example.com/a.js",
		" http://app.example.com/b.pdf#frag ",
		"not-a-url",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	targets, err := readTargets(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0] != "https://app.example.com/a.js" ||
		targets[1] != "http://app.example.com/b.pdf" {
		t.Fatalf("targets = %#v", targets)
	}
}

func TestReadTargetsHonorsLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(path, []byte("https://a.example\nhttps://b.example\nhttps://c.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	targets, err := readTargets(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("targets = %#v", targets)
	}
}

func TestRedactFindingDropsPlaintext(t *testing.T) {
	raw := []byte(`{"DetectorName":"AWS","Raw":"AKIAIOSFODNN7EXAMPLE","RawV2":"","Redacted":"AKIA...MPLE","SecretParts":{"token":"AKIAIOSFODNN7EXAMPLE"},"ExtraData":{"account":"123"},"SourceMetadata":{"Data":{"Filesystem":{"file":"/work/secret-input/1.bin","line":7}}}}`)
	line, ok := redactFinding(raw, map[string]string{"/work/secret-input/1.bin": "https://app.example.com/app.js"})
	if !ok {
		t.Fatal("finding rejected")
	}
	if strings.Contains(string(line), "AKIAIOSFODNN7EXAMPLE") || strings.Contains(string(line), `"ExtraData"`) ||
		strings.Contains(string(line), `"SecretParts"`) || strings.Contains(string(line), `"Redacted"`) {
		t.Fatalf("plaintext leaked: %s", line)
	}
	var doc map[string]any
	if err := json.Unmarshal(line, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["suncrow_source_url"] != "https://app.example.com/app.js" {
		t.Fatalf("source URL not mapped: %s", line)
	}
	if doc["suncrow_secret_preview"] != "AKIA***MPLE" {
		t.Fatalf("preview = %v", doc["suncrow_secret_preview"])
	}
	if doc["suncrow_secret_sha256"] == "" || doc["suncrow_secret_sha256"] == nil {
		t.Fatal("hash missing")
	}
}

func TestSkippedContentType(t *testing.T) {
	for _, ct := range []string{"image/png", "video/mp4", "audio/mpeg", "font/woff2", "IMAGE/PNG; charset=binary"} {
		if !skippedContentType(ct) {
			t.Fatalf("%s should be skipped", ct)
		}
	}
	for _, ct := range []string{"text/html", "application/javascript", "application/pdf", "application/json", ""} {
		if skippedContentType(ct) {
			t.Fatalf("%s should be scanned", ct)
		}
	}
}

func TestMaskSecret(t *testing.T) {
	if got := maskSecret("short"); got != "***" {
		t.Fatalf("short = %q", got)
	}
	if got := maskSecret("AKIAIOSFODNN7EXAMPLE"); got != "AKIA***MPLE" {
		t.Fatalf("long = %q", got)
	}
}
