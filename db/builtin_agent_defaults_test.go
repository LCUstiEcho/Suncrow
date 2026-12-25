package db

import (
	"strings"
	"testing"
)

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

// pentest is a chat-only assistant: its description no longer advertises a
// task-style solo pentest role, and api-recon (whose procedure needs a shell)
// is not a default skill for it (§5.11).
func TestPentestIsChatOnlyDefaults(t *testing.T) {
	for _, a := range builtinAgents {
		if a.key != "pentest" {
			continue
		}
		if strings.Contains(strings.ToLower(a.desc), "solo pentest") {
			t.Errorf("pentest description still advertises a solo pentest task role: %q", a.desc)
		}
		if a.role != "assistant" {
			t.Errorf("pentest role = %q, want assistant (chat-selectable)", a.role)
		}
	}
	for _, key := range builtinSkillVisibility["api-recon"] {
		if key == "pentest" {
			t.Errorf("api-recon must not be a default skill for pentest: %v", builtinSkillVisibility["api-recon"])
		}
	}
	if len(builtinSkillVisibility["api-recon"]) == 0 {
		t.Errorf("api-recon should stay a default skill for worker")
	}
}
