package main

import (
	"encoding/json"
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
