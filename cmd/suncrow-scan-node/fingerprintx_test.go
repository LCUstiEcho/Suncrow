package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestFingerprintxEngineCommand(t *testing.T) {
	args, out, err := engineCommand("fingerprintx", json.RawMessage(`{"fast":true,"timeout":2}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "output.jsonl" {
		t.Fatalf("output = %q", out)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-l /work/input.txt", "--json", "-o /work/output.jsonl", "-f", "-w 2000"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q: %v", want, args)
		}
	}
	if strings.Contains(joined, "-U") {
		t.Fatalf("udp flag should be off: %v", args)
	}

	args, _, err = engineCommand("fingerprintx", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), " -f") {
		t.Fatalf("fast mode should be opt-in: %v", args)
	}

	args, _, err = engineCommand("fingerprintx", json.RawMessage(`{"fast":false,"timeout":99,"udp":true}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(args, " ")
	if strings.Contains(joined, " -f") || !strings.Contains(joined, "-w 30000") || !strings.Contains(joined, "-U") {
		t.Fatalf("clamped args = %v", args)
	}
}

func TestFingerprintxTargets(t *testing.T) {
	got, err := fingerprintxTargets(
		[]string{"198.51.100.10", "2001:db8::1", "no-ports.example.com"},
		map[string]string{"198.51.100.10": "80, 443", "2001:db8::1": "22"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"198.51.100.10:80", "198.51.100.10:443", "[2001:db8::1]:22"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v", got, want)
	}
}

func TestFingerprintxTargetsRequiresPorts(t *testing.T) {
	if _, err := fingerprintxTargets([]string{"198.51.100.10"}, nil); err == nil {
		t.Fatal("expected an error without discovered ports")
	}
}
