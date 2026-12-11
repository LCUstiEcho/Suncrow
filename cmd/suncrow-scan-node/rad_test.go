package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRadCommand(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.internal:8080")
	args, out, err := engineCommand("rad", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "output.txt" {
		t.Fatalf("out = %q", out)
	}
	for _, want := range []string{
		"--url-file /work/input.txt",
		"--text-output /work/output.txt",
		"--no-banner",
		"--http-proxy http://proxy.internal:8080",
	} {
		if !strings.Contains(strings.Join(args, " "), want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
	if slices.Contains(args, "--json-output") {
		t.Fatalf("rad must not dump full request bodies: %v", args)
	}
	if !browserRequested("rad", nil) {
		t.Fatal("rad must use the Chromium resource profile")
	}
}

func TestCopyExecutable(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "rad")
	dst := filepath.Join(dir, "work", "rad")
	if err := os.Mkdir(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyExecutable(src, dst); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", info.Mode().Perm())
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "#!/bin/sh\nexit 0\n" {
		t.Fatalf("content = %q", got)
	}
}
