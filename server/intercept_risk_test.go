package server

import (
	"encoding/json"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestValidateInterceptRuleRiskLevel(t *testing.T) {
	base := interceptRuleReq{Name: "r", MatchTarget: "tool_input", MatchType: "string", Pattern: "rm -rf /", Action: "ask"}
	for _, level := range []string{"", "low", "medium", "high", "critical"} {
		req := base
		req.RiskLevel = level
		if err := validateInterceptRuleReq(req); err != nil {
			t.Errorf("risk_level %q refused: %v", level, err)
		}
	}
	for _, level := range []string{"urgent", "HIGH", "extreme"} {
		req := base
		req.RiskLevel = level
		if err := validateInterceptRuleReq(req); err == nil {
			t.Errorf("risk_level %q accepted", level)
		}
	}
}

func TestPendingDTOUsesMatchedRuleRisk(t *testing.T) {
	ruleID := int64(7)
	p := db.InterceptPending{
		ID: 11, RuleID: &ruleID, ToolName: "Bash",
		ToolInput: json.RawMessage(`{"command":"useradd demo"}`),
	}
	got := pendingDTO(p, &db.InterceptRule{ID: ruleID, Name: "Account mutation", RiskLevel: "critical"})
	if got.Risk.Level != "critical" || got.Risk.Score != 100 {
		t.Fatalf("effective risk = %+v, want critical/100", got.Risk)
	}
	if len(got.Risk.Reasons) == 0 || got.Risk.Reasons[len(got.Risk.Reasons)-1] != "matched rule risk: critical (Account mutation)" {
		t.Fatalf("reasons = %q", got.Risk.Reasons)
	}

	fallback := pendingDTO(p, nil)
	if fallback.Risk.Level != "low" {
		t.Fatalf("fallback risk = %+v, want call-only low", fallback.Risk)
	}
}
