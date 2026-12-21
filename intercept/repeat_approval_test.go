package intercept

import (
	"strconv"
	"testing"
	"time"
)

func TestValidateRepeatApprovalTTLBounds(t *testing.T) {
	for _, seconds := range []int{0, 600, 1800, 3600, 21600, 86400, 604800, MaxRepeatApprovalTTLSeconds} {
		if err := validateRepeatApprovalTTL(seconds); err != nil {
			t.Errorf("TTL %d should be accepted: %v", seconds, err)
		}
	}
	for _, seconds := range []int{-1, MaxRepeatApprovalTTLSeconds + 1} {
		if err := validateRepeatApprovalTTL(seconds); err == nil {
			t.Errorf("TTL %d should be rejected", seconds)
		}
	}
}

func TestRepeatApprovalEntryCapEvictsEarliestExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	i := Interceptor{repeatSeen: make(map[string]time.Time, maxRepeatApprovalEntries+1)}
	for n := 0; n < maxRepeatApprovalEntries; n++ {
		expiry := now.Add(2 * time.Hour)
		if n == 0 {
			expiry = now.Add(time.Minute)
		}
		i.repeatSeen["key-"+strconv.Itoa(n)] = expiry
	}
	i.storeRepeatApproval("new-key", 86400, now)
	i.repeatMu.Lock()
	defer i.repeatMu.Unlock()
	if len(i.repeatSeen) != maxRepeatApprovalEntries {
		t.Fatalf("repeat grant entries = %d, want %d", len(i.repeatSeen), maxRepeatApprovalEntries)
	}
	if _, ok := i.repeatSeen["key-0"]; ok {
		t.Fatal("earliest-expiring grant should be evicted at the cap")
	}
	if _, ok := i.repeatSeen["new-key"]; !ok {
		t.Fatal("newest grant should remain after eviction")
	}
}

func TestRepeatEligible(t *testing.T) {
	base := Decision{Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: true, MatchTarget: "tool_input"}
	if !repeatEligible(base) {
		t.Fatal("low/medium ask decision should be eligible")
	}
	for name, dec := range map[string]Decision{
		"high risk":      {Action: "ask", RuleID: 7, RiskLevel: "high", ConfigDigest: "cfg"},
		"critical risk":  {Action: "ask", RuleID: 7, RiskLevel: "critical", ConfigDigest: "cfg"},
		"no rule":        {Action: "ask", RuleID: 0, RiskLevel: "medium", ConfigDigest: "cfg"},
		"deny action":    {Action: "deny", RuleID: 7, RiskLevel: "low", ConfigDigest: "cfg"},
		"not repeatable": {Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: false},
		"non delegable":  {Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: true, NonDelegable: true},
		"obligation":     {Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: true, Obligations: []string{"api_docs"}},
		"api docs":       {Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: true, MatchTarget: APIDocsMatchTarget},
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
	dec := Decision{Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg-a", Repeatable: true, MatchTarget: "tool_input"}
	first, ok := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"nmap   -p 80  example.com"}`))
	if !ok {
		t.Fatal("expected a key")
	}
	differentWhitespace, ok := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"nmap -p 80 example.com"}`))
	if !ok || differentWhitespace == first {
		t.Fatalf("shell whitespace must not be folded into the same approval key")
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

func TestRepeatCallEligibleRejectsHighRiskAndContextChange(t *testing.T) {
	dec := Decision{Action: "ask", RuleID: 7, RiskLevel: "medium", ConfigDigest: "cfg", Repeatable: true, MatchTarget: "tool_input"}
	if repeatCallEligible(dec, "Bash", []byte(`{"command":"id"}`)) == false {
		t.Fatal("ordinary repeatable low-risk call should remain eligible")
	}
	if repeatCallEligible(dec, "Bash", []byte(`{"command":"rm -rf /tmp/x"}`)) {
		t.Fatal("call-level high risk must veto repeat approval")
	}
	first, _ := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"pwd","cwd":"/a"}`))
	second, _ := repeatApprovalKey("task-1", 0, dec, "Bash", []byte(`{"command":"pwd","cwd":"/b"}`))
	if first == second {
		t.Fatal("different working directories must not share an approval key")
	}
	versioned := dec
	versioned.RuleVersionID = 101
	nextVersion, _ := repeatApprovalKey("task-1", 0, versioned, "Bash", []byte(`{"command":"pwd","cwd":"/a"}`))
	versioned.RuleVersionID = 102
	changedVersion, _ := repeatApprovalKey("task-1", 0, versioned, "Bash", []byte(`{"command":"pwd","cwd":"/a"}`))
	if nextVersion == changedVersion {
		t.Fatal("a new rule version must not reuse an old approval grant")
	}
	versioned.RuleVersionID = 101
	versioned.PolicyRevision = 5
	revFive, _ := repeatApprovalKey("task-1", 0, versioned, "Bash", []byte(`{"command":"pwd","cwd":"/a"}`))
	versioned.PolicyRevision = 6
	revSix, _ := repeatApprovalKey("task-1", 0, versioned, "Bash", []byte(`{"command":"pwd","cwd":"/a"}`))
	if revFive == revSix {
		t.Fatal("a policy revision change must not reuse an old approval grant")
	}
	highCall := dec
	highCall.CallRiskLevel = "high"
	if repeatCallEligible(highCall, "Bash", []byte(`{"command":"id"}`)) {
		t.Fatal("decision-time high call risk must veto repeat approval")
	}
}
