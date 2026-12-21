package intercept

import "testing"

func TestRepeatEligible(t *testing.T) {
	base := Decision{Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg"}
	if !repeatEligible(base) {
		t.Fatal("low/medium ask decision should be eligible")
	}
	for name, dec := range map[string]Decision{
		"high risk":     {Action: "ask", RuleID: 7, RiskLevel: "high", ConfigDigest: "cfg"},
		"critical risk": {Action: "ask", RuleID: 7, RiskLevel: "critical", ConfigDigest: "cfg"},
		"no rule":       {Action: "ask", RuleID: 0, RiskLevel: "medium", ConfigDigest: "cfg"},
		"deny action":   {Action: "deny", RuleID: 7, RiskLevel: "low", ConfigDigest: "cfg"},
	} {
		if repeatEligible(dec) {
			t.Errorf("%s should not be eligible: %+v", name, dec)
		}
	}
	low := base
	low.RiskLevel = "low"
	if !repeatEligible(low) {
		t.Fatal("low risk ask decision should be eligible")
	}
}

func TestRepeatApprovalKey(t *testing.T) {
	dec := Decision{Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg-a"}
	first, ok := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"nmap   -p 80  example.com"}`))
	if !ok {
		t.Fatal("expected a key")
	}
	same, ok := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`))
	if !ok || same != first {
		t.Fatalf("bash whitespace should normalize to the same key: %q vs %q", first, same)
	}
	if other, ok := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"nmap -p 443 example.com"}`)); !ok || other == first {
		t.Fatalf("different command should not share a key: %q", other)
	}
	if other, ok := repeatApprovalKey("task-2", 0, dec, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`)); !ok || other == first {
		t.Fatalf("different task should not share a key: %q", other)
	}
	convKey, ok := repeatApprovalKey("", 42, dec, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`))
	if !ok || convKey == first {
		t.Fatalf("conversation scope should not share a task key: %q", convKey)
	}
	changed := dec
	changed.ConfigDigest = "cfg-b"
	if other, ok := repeatApprovalKey("task-1", 0, changed, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`)); !ok || other == first {
		t.Fatalf("changed rule digest should not share a key: %q", other)
	}
	noDigest := dec
	noDigest.ConfigDigest = ""
	if _, ok := repeatApprovalKey("task-1", 0, noDigest, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`)); ok {
		t.Fatal("a missing config digest must not produce a repeat key")
	}
	if _, ok := repeatApprovalKey("", 0, dec, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`)); ok {
		t.Fatal("a request without task or conversation scope must not produce a repeat key")
	}
}

func TestNormalizeRepeatInputJSON(t *testing.T) {
	first := normalizeRepeatInput("WebFetch", []byte(`{ "url": "https://example.com" }`))
	second := normalizeRepeatInput("WebFetch", []byte(`{"url":"https://example.com"}`))
	if first != second {
		t.Fatalf("compact JSON should be identical: %q vs %q", first, second)
	}
}
