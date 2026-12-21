package intercept

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestPreviewRulePattern(t *testing.T) {
	rule := db.InterceptRule{
		ID:          1,
		Name:        "test",
		Enabled:     true,
		MatchTarget: "tool_input",
		MatchType:   "regex",
		Pattern:     "old",
		Action:      "ask",
	}
	match, err := PreviewRulePattern(rule, `curl\s+.*--data`)
	if err != nil {
		t.Fatal(err)
	}
	if !match("Bash", []byte(`{"command":"curl -X POST https://example.com --data '{\"a\":1}'"}`)) {
		t.Fatal("candidate pattern should match")
	}
	if match("Bash", []byte(`{"command":"curl https://example.com"}`)) {
		t.Fatal("candidate pattern should not match")
	}
	if _, err := PreviewRulePattern(rule, `(`); err == nil {
		t.Fatal("invalid regex should fail to compile")
	}
	if _, err := PreviewRulePattern(rule, ""); err == nil {
		t.Fatal("empty pattern should be rejected")
	}
}

func TestPreviewRulePatternRejectsAPIDocs(t *testing.T) {
	rule := db.InterceptRule{
		ID:          2,
		Name:        "api docs",
		Enabled:     true,
		MatchTarget: APIDocsMatchTarget,
		MatchType:   "regex",
		Pattern:     "old",
		Action:      "ask",
	}
	if _, err := PreviewRulePattern(rule, "openapi"); err == nil {
		t.Fatal("api_docs rules must be rejected instead of reporting false negatives")
	}
}

func TestPreviewRulePatternArgv(t *testing.T) {
	rule := db.InterceptRule{
		ID:          3,
		Name:        "test argv",
		Enabled:     true,
		MatchTarget: "tool_input",
		MatchType:   "argv",
		Pattern:     `["git"]`,
		Action:      "ask",
	}
	match, err := PreviewRulePattern(rule, `["git","push"]`)
	if err != nil {
		t.Fatal(err)
	}
	if !match("Bash", []byte(`{"command":"git push origin main"}`)) {
		t.Fatal("candidate argv pattern should match")
	}
	if match("Bash", []byte(`{"command":"git status"}`)) {
		t.Fatal("candidate argv pattern should not match")
	}
	if _, err := PreviewRulePattern(rule, `["-x"]`); err == nil {
		t.Fatal("invalid argv pattern should be rejected")
	}
}
