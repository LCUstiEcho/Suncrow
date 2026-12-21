package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestValidateInterceptRuleTimeoutAutoAllowRisk(t *testing.T) {
	base := interceptRuleReq{
		Name: "timeout test", MatchTarget: "tool_input", MatchType: "string",
		Pattern: "nmap", Action: "ask", TimeoutEnabled: true,
		TimeoutSeconds: 60, TimeoutAction: "allow",
	}
	for _, level := range []string{"high", "critical"} {
		r := base
		r.RiskLevel = level
		if err := validateInterceptRuleReq(r); err == nil {
			t.Errorf("%s risk ask must not allow timeout auto-allow", level)
		}
	}
	for _, level := range []string{"", "low", "medium"} {
		r := base
		r.RiskLevel = level
		if err := validateInterceptRuleReq(r); err != nil {
			t.Errorf("risk %q should still be valid: %v", level, err)
		}
	}
	deny := base
	deny.Action = "deny"
	deny.RiskLevel = "high"
	if err := validateInterceptRuleReq(deny); err != nil {
		t.Errorf("timeout_action is irrelevant to deny rules: %v", err)
	}
	reserved := base
	reserved.Action, reserved.RiskLevel, reserved.Priority = "allow", "low", -1000
	if err := validateInterceptRuleReq(reserved); err == nil {
		t.Error("manual rules must not enter the reserved always-allow priority range")
	}
}

func TestBatchConfirmationDigestTracksSetAndPolicy(t *testing.T) {
	ruleID := int64(7)
	versionID := int64(21)
	rows := []db.InterceptPending{
		{ID: 2, Status: "pending", RuleID: &ruleID, RuleVersionID: &versionID, ToolName: "Bash"},
		{ID: 1, Status: "pending", RuleID: &ruleID, RuleVersionID: &versionID, ToolName: "Bash"},
	}
	first := batchConfirmationDigest(rows, 10)
	reversed := []db.InterceptPending{rows[1], rows[0]}
	if got := batchConfirmationDigest(reversed, 10); got != first {
		t.Fatal("digest must not depend on request ordering")
	}
	if got := batchConfirmationDigest(rows, 11); got == first {
		t.Fatal("policy revision change must invalidate the confirmation digest")
	}
	changed := append([]db.InterceptPending(nil), rows...)
	newVersion := int64(22)
	changed[0].RuleVersionID = &newVersion
	if got := batchConfirmationDigest(changed, 10); got == first {
		t.Fatal("rule version change must invalidate the confirmation digest")
	}
	if got := batchConfirmationDigest(rows[:1], 10); got == first {
		t.Fatal("selection change must invalidate the confirmation digest")
	}
}
