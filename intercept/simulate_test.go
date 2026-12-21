package intercept

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestSimulateReportsPriorityAndShadowedRules(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 1, Name: "ask-first", Pattern: "curl", MatchTarget: "tool_input", MatchType: "string", Action: "ask", Priority: 200, RiskLevel: "medium", Enabled: true},
		{ID: 2, Name: "deny-second", Pattern: "curl", MatchTarget: "tool_input", MatchType: "string", Action: "deny", Priority: 100, RiskLevel: "high", Enabled: true},
		{ID: 3, Name: "api-docs", Pattern: "docs", MatchTarget: "api_docs", MatchType: "regex", Action: "ask", Priority: 10, Enabled: true},
	})
	res, err := ic.Simulate("Bash", []byte(`{"command":"curl https://example.test"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.ToolEnabled || res.Decision == nil || res.Decision.RuleName != "ask-first" || res.Decision.Action != "ask" {
		t.Fatalf("unexpected decision: %+v", res.Decision)
	}
	if len(res.Matches) != 2 || !res.Matches[0].Effective || !res.Matches[1].Shadowed || res.Matches[1].ShadowedBy != "ask-first" {
		t.Fatalf("unexpected matches: %+v", res.Matches)
	}
	foundAPIDocsNote := false
	for _, note := range res.Notes {
		if strings.Contains(note, "api_docs") {
			foundAPIDocsNote = true
		}
	}
	if !foundAPIDocsNote {
		t.Fatalf("expected stateful api_docs note, got %v", res.Notes)
	}
}

func TestSimulateNoMatchExplainsFallback(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{
		{ID: 1, Name: "deny-rm", Pattern: "rm -rf", MatchTarget: "tool_input", MatchType: "string", Action: "deny", Priority: 100, Enabled: true},
	})
	res, err := ic.Simulate("Bash", []byte(`{"command":"ls /tmp"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != nil || len(res.Matches) != 0 || len(res.Notes) == 0 {
		t.Fatalf("unexpected simulation result: %+v", res)
	}
}
