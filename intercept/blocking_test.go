package intercept

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// MatchBlocking is the target-only guard's view of the policy: allow rules are
// ignored, an ask still needs a human, and a deny wins over an ask even when the
// ask has the higher priority.
func TestMatchBlockingIgnoresAllowAndPrefersDeny(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 1, Name: "allow all Bash", Enabled: true, Priority: 500,
			MatchTarget: "tool_name", MatchType: "regex", Action: "allow", Pattern: `^Bash$`},
		{ID: 2, Name: "ask nmap", Enabled: true, Priority: 100,
			MatchTarget: "tool_input", MatchType: "string", Action: "ask", Pattern: "nmap",
			Message: "nmap needs approval", TimeoutEnabled: true, TimeoutSeconds: 60, TimeoutAction: "deny"},
		{ID: 3, Name: "deny recursive delete", Enabled: true, Priority: 10,
			MatchTarget: "tool_input", MatchType: "string", Action: "deny", Pattern: "rm -rf",
			Message: "recursive delete is forbidden"},
	})

	dec, ok := ic.MatchBlocking("Bash", []byte(`{"command":"nmap 203.0.113.7"}`))
	if !ok || dec.Action != "ask" || dec.RuleID != 2 || !dec.TimeoutEnabled ||
		dec.TimeoutSeconds != 60 || dec.TimeoutAction != "deny" {
		t.Fatalf("nmap: %+v, %v; want the ask with its timeout", dec, ok)
	}

	dec, ok = ic.MatchBlocking("Bash", []byte(`{"command":"nmap 203.0.113.7 && rm -rf /tmp/x"}`))
	if !ok || dec.Action != "deny" || dec.RuleID != 3 {
		t.Fatalf("nmap plus delete: %+v, %v; want the lower-priority deny", dec, ok)
	}

	if dec, ok := ic.MatchBlocking("Bash", []byte(`{"command":"ls -la"}`)); ok {
		t.Fatalf("a benign call matched: %+v", dec)
	}
}
