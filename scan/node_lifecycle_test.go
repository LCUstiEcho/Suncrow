package scan

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestVersionDriftNormalizesPrefix(t *testing.T) {
	if VersionDrift("v1.2.3", "1.2.3") {
		t.Fatal("v-prefixed and bare versions must compare equal")
	}
	if !VersionDrift("1.2.2", "1.2.3") {
		t.Fatal("different versions must drift")
	}
	if !VersionDrift("", "1.2.3") {
		t.Fatal("an unreported version must count as drift")
	}
	if VersionDrift("anything", "") {
		t.Fatal("an unknown control-plane build disables drift judgement")
	}
}

func TestEvaluateNodeHealthUsesObservedCapacity(t *testing.T) {
	node := &Node{
		MaxConcurrency: 8,
		Capabilities: json.RawMessage(`{
			"max_concurrency": 8,
			"hardware": {
				"cpu_cores": 4,
				"load_1": 0.5,
				"mem_total_bytes": 8589934592,
				"mem_available_bytes": 4294967296,
				"disk_total_bytes": 107374182400,
				"disk_free_bytes": 21474836480,
				"interfaces": [{"name":"eth0","state":"up","addresses":["10.0.0.2/24"]}]
			}
		}`),
	}
	health := EvaluateNodeHealth(node, "v1.0.0")
	if health.ResourceState != ResourceStateOK {
		t.Fatalf("resource state = %s, warnings %v", health.ResourceState, health.ResourceWarnings)
	}
	if health.EffectiveConcurrency != 4 {
		t.Fatalf("effective concurrency = %d, want 4 (memory-bound)", health.EffectiveConcurrency)
	}
	if health.NetworkUp != 1 {
		t.Fatalf("network up = %d, want 1", health.NetworkUp)
	}
}

func TestEvaluateNodeHealthStopsAtCriticalPressure(t *testing.T) {
	node := &Node{
		MaxConcurrency: 4,
		Capabilities: json.RawMessage(`{
			"hardware": {
				"cpu_cores": 8,
				"load_1": 13,
				"mem_total_bytes": 8589934592,
				"mem_available_bytes": 268435456,
				"disk_total_bytes": 107374182400,
				"disk_free_bytes": 1073741824,
				"interfaces": [{"name":"eth0","state":"down","addresses":["10.0.0.2/24"]}]
			}
		}`),
	}
	health := EvaluateNodeHealth(node, "v1.0.0")
	if health.ResourceState != ResourceStateCritical {
		t.Fatalf("resource state = %s, want critical", health.ResourceState)
	}
	if health.EffectiveConcurrency != 0 {
		t.Fatalf("effective concurrency = %d, want 0", health.EffectiveConcurrency)
	}
	for _, want := range []string{"cpu_saturated", "memory_saturated", "network_unavailable"} {
		if !slices.Contains(health.ResourceWarnings, want) {
			t.Errorf("warnings %v missing %s", health.ResourceWarnings, want)
		}
	}
}

func TestEligibleEnginesFiltersByHardware(t *testing.T) {
	node := &Node{
		MaxConcurrency: 2,
		Capabilities: json.RawMessage(`{
			"engines": ["subfinder", "nuclei"],
			"hardware": {
				"cpu_cores": 1,
				"mem_available_bytes": 134217728,
				"disk_free_bytes": 134217728,
				"interfaces": [{"name":"eth0","state":"up","addresses":["10.0.0.2/24"]}]
			}
		}`),
	}
	got := EligibleEngines(node)
	if !slices.Equal(got, []string{"subfinder"}) {
		t.Fatalf("eligible engines = %v, want [subfinder]", got)
	}

	node.Capabilities = json.RawMessage(`{
		"engines": ["subfinder"],
		"hardware": {"cpu_cores": 8, "interfaces": [{"name":"eth0","state":"down"}]}
	}`)
	if got := EligibleEngines(node); len(got) != 0 {
		t.Fatalf("engine without a usable NIC = %v, want none", got)
	}
}

func TestEligibleEnginesKeepsLegacyNodeUnfiltered(t *testing.T) {
	node := &Node{Capabilities: json.RawMessage(`{}`)}
	if got := EligibleEngines(node); got != nil {
		t.Fatalf("legacy node engines = %v, want nil", got)
	}
}
