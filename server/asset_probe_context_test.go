package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/intercept"
)

func TestWithAssetProbeContextCarriesTargetGateAndSandboxScope(t *testing.T) {
	task := &Task{ID: "42"}
	ctx := withAssetProbeContext(t.Context(), task, agent.SandboxRunInfo{
		TaskID:       "42",
		ScopeDomains: []string{"example.com"},
		ScopeCIDRs:   []string{"203.0.113.0/24"},
	})

	scope, ok := intercept.TargetScopeFromContext(ctx)
	if !ok {
		t.Fatal("target-gate scope missing from probe context")
	}
	if scope.TaskID != "42" {
		t.Fatalf("target-gate task = %q, want 42", scope.TaskID)
	}

	info, ok := agent.ResolveSandboxRunInfo(ctx)
	if !ok {
		t.Fatal("sandbox run info missing from probe context")
	}
	if info.TaskID != "42" {
		t.Fatalf("sandbox task = %q, want 42", info.TaskID)
	}
	if len(info.ScopeDomains) != 1 || info.ScopeDomains[0] != "example.com" {
		t.Fatalf("sandbox domains = %#v, want example.com", info.ScopeDomains)
	}
	if len(info.ScopeCIDRs) != 1 || info.ScopeCIDRs[0] != "203.0.113.0/24" {
		t.Fatalf("sandbox CIDRs = %#v, want 203.0.113.0/24", info.ScopeCIDRs)
	}
}

func TestWithAssetProbeContextWithoutTaskReturnsBaseContext(t *testing.T) {
	ctx := withAssetProbeContext(t.Context(), nil, agent.SandboxRunInfo{})
	if _, ok := intercept.TargetScopeFromContext(ctx); ok {
		t.Fatal("nil task should not add a target-gate scope")
	}
	if _, ok := agent.ResolveSandboxRunInfo(ctx); ok {
		t.Fatal("empty sandbox info should not be attached")
	}
}
