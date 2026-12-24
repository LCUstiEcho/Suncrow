package intercept

import (
	"slices"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

const destructorConfirmInput = `{"host":"example.com","confirm_token":"tok-123"}`

// A destructor mutation always gets the built-in ask, whatever the rules say:
// an allow-all rule at a higher priority cannot lower it.
func TestDestructorMutationAlwaysAsks(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 2, Name: "user allow all", Enabled: true, Priority: 500,
			MatchTarget: "tool_name", MatchType: "regex", Pattern: `.*`, Action: "allow"},
	})
	dec, ok := ic.MatchDestructor("delete_assets_by_host", []byte(destructorConfirmInput))
	if !ok || dec.Action != "ask" {
		t.Fatalf("got %+v ok=%v, want the built-in ask", dec, ok)
	}
	if !dec.NonDelegable {
		t.Fatalf("destructor ask must not be delegable: %+v", dec)
	}
	if dec.Repeatable || dec.TimeoutEnabled {
		t.Fatalf("destructor ask must not be repeatable or time-released: %+v", dec)
	}
	if !slices.Contains(dec.Obligations, "destructor") {
		t.Fatalf("obligations = %v, want destructor", dec.Obligations)
	}
	if dec.RiskLevel != "high" {
		t.Fatalf("risk level = %q, want high", dec.RiskLevel)
	}
}

// No seeded rule is needed: with an empty rule list the built-in ask still answers.
func TestDestructorAskNeedsNoRule(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	dec, ok := ic.MatchDestructor("delete_assets_by_host", []byte(destructorConfirmInput))
	if !ok || dec.Action != "ask" || !dec.NonDelegable {
		t.Fatalf("got %+v ok=%v, want the built-in ask", dec, ok)
	}
}

// The dry-run (no confirm_token) is read-only and never raises the gate.
func TestDestructorDryRunIsNotGated(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	if dec, ok := ic.MatchDestructor("delete_assets_by_host", []byte(`{"host":"example.com"}`)); ok {
		t.Fatalf("dry-run answered the destructor gate: %+v", dec)
	}
	if dec, ok := ic.MatchDestructor("delete_assets_by_host", []byte(`{"host":"example.com","confirm_token":"  "}`)); ok {
		t.Fatalf("blank confirm_token answered the destructor gate: %+v", dec)
	}
}

// Other tools never enter the destructor gate, even with a confirm_token field.
func TestDestructorGateIgnoresOtherTools(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	if dec, ok := ic.MatchDestructor("Bash", []byte(destructorConfirmInput)); ok {
		t.Fatalf("Bash answered the destructor gate: %+v", dec)
	}
	if IsDestructorTool("Bash") {
		t.Fatal("Bash is not a destructor tool")
	}
	if !IsDestructorTool("delete_assets_by_host") {
		t.Fatal("delete_assets_by_host is a destructor tool")
	}
}

// A matching deny rule is stricter than the built-in ask and wins.
func TestDestructorDenyRuleWins(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 3, Name: "no global deletes", Enabled: true, Priority: 10,
			MatchTarget: "tool_input", MatchType: "string", Pattern: "confirm_token", Action: "deny", Message: "deletes are disabled"},
	})
	dec, ok := ic.MatchDestructor("delete_assets_by_host", []byte(destructorConfirmInput))
	if !ok || dec.Action != "deny" || dec.RuleID != 3 || dec.Message != "deletes are disabled" {
		t.Fatalf("got %+v ok=%v, want the deny rule to win", dec, ok)
	}
	if !dec.NonDelegable || !slices.Contains(dec.Obligations, "destructor") {
		t.Fatalf("deny decision lost its destructor marking: %+v", dec)
	}
}
