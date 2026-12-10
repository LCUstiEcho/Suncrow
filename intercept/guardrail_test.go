package intercept

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestIsPlatformRuleName(t *testing.T) {
	for _, name := range []string{
		"[built-in] Recursive force delete rm -rf",
		"[guardrail] Server secret or DSN access",
	} {
		if !isPlatformRuleName(name) {
			t.Errorf("%q should be a platform rule", name)
		}
	}
	for _, name := range []string{"[hardening] no egress", "My custom rule"} {
		if isPlatformRuleName(name) {
			t.Errorf("%q should not be a platform rule", name)
		}
	}
}

// The V6 server-secret deny moved to [guardrail]; MatchBuiltin must still
// enforce it as a platform deny, not ignore it as a user rule.
func TestGuardrailDenyIsEnforcedByMatchBuiltin(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{{
		ID: 1, Name: "[guardrail] Server secret or DSN access", Enabled: true, Priority: 95,
		MatchTarget: "tool_input", MatchType: "regex", Pattern: `cat /app/keys`,
		Action: "deny", Message: "reading server keys is forbidden",
	}})
	dec, ok := ic.MatchBuiltin("Bash", []byte(`{"command":"cat /app/keys/server.key"}`))
	if !ok || dec.Action != "deny" || dec.RuleID != 1 {
		t.Fatalf("MatchBuiltin = %+v, %v; want the guardrail deny", dec, ok)
	}
}
