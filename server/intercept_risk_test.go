package server

import "testing"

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
