package intercept

import (
	"slices"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

const companyScopeConfirmInput = `{"company":"Acme","scope":"acme.test","reason":"whois","confirm_token":"tok-123"}`

// A confirming add_company_scope call always gets the built-in ask, whatever
// the rules say: an allow-all rule at a higher priority cannot lower it.
func TestCompanyScopeWriteAlwaysAsks(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 2, Name: "user allow all", Enabled: true, Priority: 500,
			MatchTarget: "tool_name", MatchType: "regex", Pattern: `.*`, Action: "allow"},
	})
	dec, ok := ic.MatchCompanyScopeWrite("add_company_scope", []byte(companyScopeConfirmInput))
	if !ok || dec.Action != "ask" {
		t.Fatalf("got %+v ok=%v, want the built-in ask", dec, ok)
	}
	if !dec.NonDelegable {
		t.Fatalf("company scope ask must not be delegable: %+v", dec)
	}
	if dec.Repeatable || dec.TimeoutEnabled {
		t.Fatalf("company scope ask must not be repeatable or time-released: %+v", dec)
	}
	if !slices.Contains(dec.Obligations, "company_scope") {
		t.Fatalf("obligations = %v, want company_scope", dec.Obligations)
	}
	if dec.RiskLevel != "high" {
		t.Fatalf("risk level = %q, want high", dec.RiskLevel)
	}
}

// No seeded rule is needed: with an empty rule list the built-in ask still answers.
func TestCompanyScopeAskNeedsNoRule(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	dec, ok := ic.MatchCompanyScopeWrite("add_company_scope", []byte(companyScopeConfirmInput))
	if !ok || dec.Action != "ask" || !dec.NonDelegable {
		t.Fatalf("got %+v ok=%v, want the built-in ask", dec, ok)
	}
}

// The dry-run (no confirm_token) is read-only and never raises the gate.
func TestCompanyScopeDryRunIsNotGated(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	if dec, ok := ic.MatchCompanyScopeWrite("add_company_scope", []byte(`{"company":"Acme","scope":"acme.test","reason":"whois"}`)); ok {
		t.Fatalf("dry-run answered the company scope gate: %+v", dec)
	}
	if dec, ok := ic.MatchCompanyScopeWrite("add_company_scope", []byte(`{"company":"Acme","scope":"acme.test","confirm_token":"  "}`)); ok {
		t.Fatalf("blank confirm_token answered the company scope gate: %+v", dec)
	}
}

// Other tools never enter the company scope gate, even with a confirm_token field.
func TestCompanyScopeGateIgnoresOtherTools(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	if dec, ok := ic.MatchCompanyScopeWrite("Bash", []byte(companyScopeConfirmInput)); ok {
		t.Fatalf("Bash answered the company scope gate: %+v", dec)
	}
	if IsCompanyScopeWriteTool("Bash") {
		t.Fatal("Bash is not a company scope write tool")
	}
	if !IsCompanyScopeWriteTool("add_company_scope") {
		t.Fatal("add_company_scope is a company scope write tool")
	}
	// The destructor gate and the company scope gate are distinct.
	if IsDestructorMutation("add_company_scope", []byte(companyScopeConfirmInput)) {
		t.Fatal("add_company_scope must not enter the destructor gate")
	}
}

// A matching deny rule is stricter than the built-in ask and wins.
func TestCompanyScopeDenyRuleWins(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 3, Name: "no company writes", Enabled: true, Priority: 10,
			MatchTarget: "tool_input", MatchType: "string", Pattern: "confirm_token", Action: "deny", Message: "company writes are disabled"},
	})
	dec, ok := ic.MatchCompanyScopeWrite("add_company_scope", []byte(companyScopeConfirmInput))
	if !ok || dec.Action != "deny" || dec.RuleID != 3 || dec.Message != "company writes are disabled" {
		t.Fatalf("got %+v ok=%v, want the deny rule to win", dec, ok)
	}
	if !dec.NonDelegable || !slices.Contains(dec.Obligations, "company_scope") {
		t.Fatalf("deny decision lost its company_scope marking: %+v", dec)
	}
}
