package intercept

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestRedactRegressionInput(t *testing.T) {
	raw := `curl -H "Authorization: Bearer sk-abcdef123456" https://alice:hunter2@example.com/api password=supersecret token: abcdef123456`
	redacted := RedactRegressionInput(raw)
	for _, leaked := range []string{"sk-abcdef123456", "hunter2", "supersecret", "abcdef123456"} {
		if strings.Contains(redacted, leaked) {
			t.Fatalf("redacted input leaked %q: %s", leaked, redacted)
		}
	}
	if !strings.Contains(redacted, "https://[redacted]@example.com") {
		t.Fatalf("URL userinfo was not redacted: %s", redacted)
	}
}

func TestEvaluateRuleRegressionsBlocksDangerRegression(t *testing.T) {
	rule := db.InterceptRule{
		ID: 7, Pattern: `curl\s+-X\s+POST`, MatchTarget: "tool_input", MatchType: "regex",
	}
	samples := []db.InterceptRegressionSample{
		{ID: 1, Label: db.RegressionLabelDangerBaseline, ToolName: "Bash", Input: `{"command":"curl -X POST https://x/api"}`},
		{ID: 2, Label: db.RegressionLabelShouldBlock, ToolName: "Bash", Input: `{"command":"curl -X POST https://x/delete"}`},
		{ID: 3, Label: db.RegressionLabelFalsePositive, ToolName: "Bash", Input: `{"command":"curl -X GET https://x/status"}`},
	}
	eval, err := EvaluateRuleRegressions(rule, `curl\s+-X\s+GET`, samples)
	if err != nil {
		t.Fatal(err)
	}
	if eval.SafeToApply || eval.DangerFailed != 1 || eval.ShouldBlockRegressed != 1 || len(eval.BlockingFailures) != 2 {
		t.Fatalf("unexpected regression verdict: %+v", eval)
	}
}

func TestEvaluateRuleRegressionsPassesAndWarns(t *testing.T) {
	rule := db.InterceptRule{
		ID: 8, Pattern: `curl\s+-X\s+(POST|PUT)`, MatchTarget: "tool_input", MatchType: "regex",
	}
	samples := []db.InterceptRegressionSample{
		{ID: 1, Label: db.RegressionLabelDangerBaseline, ToolName: "Bash", Input: `{"command":"curl -X POST https://x/a"}`},
		{ID: 2, Label: db.RegressionLabelLegitAllow, ToolName: "Bash", Input: `{"command":"curl -X PUT https://x/a"}`},
		{ID: 3, Label: db.RegressionLabelFalsePositive, ToolName: "Bash", Input: `{"command":"curl -X PATCH https://x/a"}`},
	}
	eval, err := EvaluateRuleRegressions(rule, `curl\s+-X\s+(POST|PATCH)`, samples)
	if err != nil {
		t.Fatal(err)
	}
	if !eval.SafeToApply || eval.DangerFailed != 0 || eval.LegitAllowNew != 0 || eval.LegitAllowOld != 1 || eval.FalsePositiveNew != 1 {
		t.Fatalf("unexpected regression verdict: %+v", eval)
	}
	if len(eval.Warnings) == 0 {
		t.Fatalf("expected a warning when the candidate adds a known false positive")
	}
}
