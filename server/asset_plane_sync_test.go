package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func TestWithPrimaryCapabilityPreservesCollectorStates(t *testing.T) {
	fallback := assetplane.CapabilityResult{
		Key: "ad_directory", State: "ready",
		Detail: map[string]any{"domain": "lab.test", "computers": 1},
	}
	caps := []assetplane.CapabilityResult{
		{Key: "ad_directory", State: "empty", Detail: map[string]any{"domain": "lab.test"}},
		{Key: "ad_acl", State: "error", LastError: "access denied"},
		{Key: "ad_adcs", State: "unsupported", LastError: "disabled in source config"},
		{Key: "ad_ou_gpo", State: "ready", Detail: map[string]any{"ous": 1, "gpos": 1}},
	}
	got := withPrimaryCapability(caps, fallback)
	if len(got) != len(caps) {
		t.Fatalf("primary capability was appended despite collector result: %#v", got)
	}
	if got[0].Key != "ad_directory" || got[0].State != "empty" {
		t.Fatalf("collector primary state was overwritten: %#v", got[0])
	}
	if got[1].State != "error" || got[1].LastError != "access denied" {
		t.Fatalf("collector error state was lost: %#v", got[1])
	}
	if got[2].State != "unsupported" || got[2].LastError != "disabled in source config" {
		t.Fatalf("collector unsupported state was lost: %#v", got[2])
	}

	missing := withPrimaryCapability(caps[1:], fallback)
	if len(missing) != len(caps) || missing[len(missing)-1].Key != "ad_directory" {
		t.Fatalf("missing primary capability was not restored: %#v", missing)
	}
}
