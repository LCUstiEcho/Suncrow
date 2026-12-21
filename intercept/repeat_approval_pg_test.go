package intercept

import (
	"context"
	"testing"
)

func TestRepeatApprovalAuditAndConfigDigestPG(t *testing.T) {
	d := targetTestDB(t)
	ic := New(d)
	prev, hadPrev, err := d.GetSetting(settingRepeatApprovalTTL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadPrev {
			_ = d.SetSetting(settingRepeatApprovalTTL, prev)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, settingRepeatApprovalTTL)
		}
	})
	marker := "repeat-approval-test-" + t.Name()
	rule, err := d.CreateInterceptRule(marker, "tool_input", "string", marker, "ask", "test", "medium", 10, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id=$1`, marker)
		_, _ = d.Exec(`DELETE FROM intercept_rules WHERE id=$1`, rule.ID)
	})
	if err := ic.SetAutoTuningConfig(AutoTuningConfig{RepeatApprovalTTLSeconds: 600}); err != nil {
		t.Fatal(err)
	}
	dec := Decision{
		Action: "ask", RuleID: rule.ID, RiskLevel: "medium", ConfigDigest: "cfg-a",
		Message: "ask", Repeatable: true, MatchTarget: "tool_input",
		RuleVersionID: rule.VersionID, RuleVersion: rule.Version,
	}
	input := []byte(`{"command":"id"}`)
	ic.rememberRepeatApproval(marker, 0, dec, "Bash", input)
	if !ic.tryRepeatApproval(context.Background(), 0, marker, "agent", dec, "Bash", input) {
		t.Fatal("a matching low-risk repeat grant should be allowed")
	}
	var source, decidedBy, status string
	if err := d.QueryRow(
		`SELECT decision_source, decided_by, status FROM intercept_pending WHERE task_id=$1 ORDER BY id DESC LIMIT 1`,
		marker,
	).Scan(&source, &decidedBy, &status); err != nil {
		t.Fatal(err)
	}
	if source != "repeat" || decidedBy != "auto" || status != "allowed" {
		t.Fatalf("repeat row = (%q, %q, %q), want (repeat, auto, allowed)", source, decidedBy, status)
	}

	changed := dec
	changed.ConfigDigest = "cfg-b"
	if ic.tryRepeatApproval(context.Background(), 0, marker, "agent", changed, "Bash", input) {
		t.Fatal("a rule config change must invalidate the repeat grant")
	}

	badInput := []byte(`not-json`)
	ic.rememberRepeatApproval(marker, 0, dec, "Bash", badInput)
	if ic.tryRepeatApproval(context.Background(), 0, marker, "agent", dec, "Bash", badInput) {
		t.Fatal("an audit write failure must fail closed and ask again")
	}
}
