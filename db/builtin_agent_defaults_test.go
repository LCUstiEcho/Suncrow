package db

import "testing"

// pentest is an interactive chat session and deliberately runs without a
// per-run wall clock (0 = unlimited, labelled "0 = unlimited" on the Agents
// page). Every other built-in agent stays on the shared 1200s seed default
// (nil → COALESCE 1200 in seedBuiltins).
func TestBuiltinAgentRunSecondsDefaults(t *testing.T) {
	got := map[string]*int{}
	for _, a := range builtinAgents {
		got[a.key] = a.runSeconds
	}
	if p, ok := got["pentest"]; !ok || p == nil || *p != 0 {
		t.Fatalf("pentest run_seconds default = %v, want explicit 0 (unlimited)", p)
	}
	for _, key := range []string{"goals", "planner", "mainagent", "worker", "auto"} {
		if v, ok := got[key]; !ok || v != nil {
			t.Errorf("%s run_seconds should follow the 1200s seed default, got %v", key, v)
		}
	}
}
