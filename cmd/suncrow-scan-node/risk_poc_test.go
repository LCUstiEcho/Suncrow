package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestNucleiTemplateIDsMapToIDFlag(t *testing.T) {
	args, out, err := engineCommand("nuclei", json.RawMessage(
		`{"template_ids":["CVE-2021-41773"],"rate":5,"timeout":10,"retry":1}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "output.jsonl" {
		t.Fatalf("output = %q", out)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-id CVE-2021-41773") {
		t.Fatalf("template_ids must map to -id: %v", args)
	}
	if !strings.Contains(joined, "-timeout 10") || !strings.Contains(joined, "-retries 1") {
		t.Fatalf("baseline nuclei params missing: %v", args)
	}
}

func TestNucleiTemplateIDsSplitAndDeduplicate(t *testing.T) {
	args, _, err := engineCommand("nuclei", json.RawMessage(
		`{"template_ids":"CVE-2021-41773, CVE-2021-41773,CVE-2022-22965"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-id CVE-2021-41773,CVE-2022-22965") {
		t.Fatalf("comma separated template_ids = %v", args)
	}
}

func TestValidateContentParamsRejectsBadTemplateIDs(t *testing.T) {
	cases := []map[string]any{
		{"template_ids": []any{"CVE-2021-41773", "../evil"}},
		{"template_ids": []any{}},
		{"template_ids": 42},
	}
	for _, params := range cases {
		if err := scan.ValidateContentParams("nuclei", params); err == nil {
			t.Fatalf("expected validation error for %v", params)
		}
	}
	if err := scan.ValidateContentParams("nuclei", map[string]any{"template_ids": []any{"CVE-2021-41773"}}); err != nil {
		t.Fatalf("valid template_ids rejected: %v", err)
	}
	if err := scan.ValidateContentParams("httpx", map[string]any{"template_ids": []any{"CVE-2021-41773"}}); err == nil {
		t.Fatal("template_ids must be rejected for non-nuclei engines")
	}
}
