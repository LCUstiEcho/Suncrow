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

func TestEvaluateNodeHealthAutoModeDerivesFromHardware(t *testing.T) {
	caps := func(load string) json.RawMessage {
		return json.RawMessage(`{
			"max_concurrency": 1,
			"concurrency_mode": "auto",
			"hardware": {
				"cpu_cores": 4,
				"load_1": ` + load + `,
				"mem_total_bytes": 4067987456,
				"mem_available_bytes": 3286863872,
				"disk_total_bytes": 84053143552,
				"disk_free_bytes": 47909752832,
				"interfaces": [{"name":"eth0","state":"up","addresses":["172.17.0.2/16"]}]
			}
		}`)
	}

	node := &Node{Kind: NodeKindRemote, MaxConcurrency: 1, Capabilities: caps("0.2")}
	health := EvaluateNodeHealth(node, "v1.0.0")
	if health.ConcurrencyMode != ConcurrencyModeAuto {
		t.Fatalf("concurrency mode = %q, want auto", health.ConcurrencyMode)
	}
	if health.ResourceState != ResourceStateOK {
		t.Fatalf("resource state = %s, warnings %v", health.ResourceState, health.ResourceWarnings)
	}
	if health.ConfiguredConcurrency != 2 || health.EffectiveConcurrency != 2 {
		t.Fatalf("configured/effective = %d/%d, want 2/2", health.ConfiguredConcurrency, health.EffectiveConcurrency)
	}

	node.Capabilities = caps("4.1")
	health = EvaluateNodeHealth(node, "v1.0.0")
	if health.ResourceState != ResourceStateWarning {
		t.Fatalf("resource state = %s, want warning", health.ResourceState)
	}
	if health.ConfiguredConcurrency != 2 || health.EffectiveConcurrency != 1 {
		t.Fatalf("configured/effective = %d/%d, want 2/1 under cpu pressure", health.ConfiguredConcurrency, health.EffectiveConcurrency)
	}
}

func TestEvaluateNodeHealthFixedCeilingUsesEnvelope(t *testing.T) {
	node := &Node{
		Kind:           NodeKindRemote,
		MaxConcurrency: 6,
		Capabilities: json.RawMessage(`{
			"max_concurrency": 6,
			"concurrency_mode": "fixed",
			"capacity_envelope": {"engine_cpus": 4, "engine_memory_bytes": 1073741824},
			"hardware": {
				"cpu_cores": 8,
				"load_1": 0.1,
				"mem_total_bytes": 17179869184,
				"mem_available_bytes": 12884901888,
				"disk_total_bytes": 107374182400,
				"disk_free_bytes": 53687091200,
				"interfaces": [{"name":"eth0","state":"up","addresses":["10.0.0.2/24"]}]
			}
		}`),
	}
	health := EvaluateNodeHealth(node, "v1.0.0")
	if health.ResourceState != ResourceStateOK {
		t.Fatalf("resource state = %s, warnings %v", health.ResourceState, health.ResourceWarnings)
	}
	if health.ConfiguredConcurrency != 6 {
		t.Fatalf("configured concurrency = %d, want 6", health.ConfiguredConcurrency)
	}
	if health.EffectiveConcurrency != 4 {
		t.Fatalf("effective concurrency = %d, want 4 (cpu envelope bound)", health.EffectiveConcurrency)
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
