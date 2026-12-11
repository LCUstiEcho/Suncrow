package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTrufflehogCommand(t *testing.T) {
	args, out, err := engineCommand("trufflehog", json.RawMessage(`{"max_urls":300,"max_bytes":1048576,"timeout":15,"concurrency":4}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "output.jsonl" {
		t.Fatalf("out = %q", out)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--input /work/input.txt", "--out /work/output.jsonl", "--dir /work/secret-input",
		"--max-urls 300", "--max-bytes 1048576", "--timeout 15s", "--concurrency 4", "--no-verification",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
}

func TestTrufflehogCommandVerificationOptIn(t *testing.T) {
	args, _, err := engineCommand("trufflehog", json.RawMessage(`{"verify":true}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), "--no-verification") {
		t.Fatalf("verification flag leaked: %v", args)
	}
}

func TestTrufflehogCommandClamps(t *testing.T) {
	args, _, err := engineCommand("trufflehog", json.RawMessage(`{"max_urls":0,"max_bytes":1,"timeout":999,"concurrency":99}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--max-urls 1", "--max-bytes 65536", "--timeout 60s", "--concurrency 32"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
}
