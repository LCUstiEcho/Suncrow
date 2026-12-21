package intercept

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func snapshotSettings(t *testing.T, d *db.DB, keys ...string) {
	t.Helper()
	values := map[string]string{}
	existed := map[string]bool{}
	for _, key := range keys {
		value, ok, err := d.GetSetting(key)
		if err != nil {
			t.Fatal(err)
		}
		values[key], existed[key] = value, ok
	}
	t.Cleanup(func() {
		for _, key := range keys {
			if existed[key] {
				_, _ = d.Exec(`UPDATE settings SET value=$2 WHERE key=$1`, key, values[key])
			} else {
				_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, key)
			}
		}
	})
}

func TestRuntimeControlsPausePG(t *testing.T) {
	d := targetTestDB(t)
	ic := New(d)
	snapshotSettings(t, d,
		settingRepeatApprovalTTL,
		settingRuntimePauseAutoApproval,
		settingRuntimePauseLLMAutoAllow,
		settingRuntimePauseStartedAt,
		settingJudgeEnabled, settingJudgeMode, settingJudgeProfileID, settingJudgePrompt,
		settingJudgeTimeoutSecs, settingJudgeFailAction, settingJudgeAskTimeoutSecs, settingJudgeAskTimeoutAction,
	)
	marker := "runtime-pause-test-" + strings.ReplaceAll(t.Name(), "/", "-")
	rule, err := d.CreateInterceptRule(marker, "tool_input", "string", marker, "ask", "test", "medium", 10, true, true, 600, "allow")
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
	controls := DefaultRuntimeControls()
	controls.PauseAutoApproval = false
	controls.PauseLLMAutoAllow = false
	if _, err := ic.SetRuntimeControls(controls, db.RuleChange{Actor: "tester", Reason: "test baseline"}); err != nil {
		t.Fatal(err)
	}
	dec := Decision{
		Action: "ask", RuleID: rule.ID, RiskLevel: "medium", ConfigDigest: "cfg-pause",
		Message: "ask", Repeatable: true, MatchTarget: "tool_input",
		RuleVersionID: rule.VersionID, RuleVersion: rule.Version,
	}
	input := []byte(`{"command":"id"}`)
	ic.rememberRepeatApproval(marker, 0, dec, "Bash", input)
	if !ic.tryRepeatApproval(context.Background(), 0, marker, "agent", dec, "Bash", input) {
		t.Fatal("repeat approval should work while controls are not paused")
	}
	controls.PauseAutoApproval = true
	if _, err := ic.SetRuntimeControls(controls, db.RuleChange{Actor: "tester", Reason: "pause test"}); err != nil {
		t.Fatal(err)
	}
	if ic.tryRepeatApproval(context.Background(), 0, marker, "agent", dec, "Bash", input) {
		t.Fatal("pause must clear and reject repeat grants")
	}

	timed := Decision{
		Action: "ask", RuleID: rule.ID, RiskLevel: "medium", Message: "timed ask",
		TimeoutEnabled: true, TimeoutSeconds: 1, TimeoutAction: "allow",
	}
	ctx := WithTaskContext(context.Background(), marker, "agent", nil)
	started := time.Now()
	if allowed, _ := ic.HandleAskDetailed(ctx, 0, timed, "Bash", input); allowed {
		t.Fatal("timeout auto-allow must be denied while automatic approvals are paused")
	}
	if time.Since(started) < 800*time.Millisecond {
		t.Fatal("paused timeout returned before the decision window elapsed")
	}
	var reason string
	if err := d.QueryRow(`SELECT audit->>'decision_reason' FROM intercept_pending WHERE task_id=$1 ORDER BY id DESC LIMIT 1`, marker).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reason, "automatic allow is paused") {
		t.Fatalf("timeout reason = %q, want pause explanation", reason)
	}

	controls.PauseAutoApproval = false
	controls.PauseLLMAutoAllow = true
	if _, err := ic.SetRuntimeControls(controls, db.RuleChange{Actor: "tester", Reason: "pause LLM test"}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		settingJudgeEnabled:          "true",
		settingJudgeMode:             JudgeModeFreeform,
		settingJudgeProfileID:        "0",
		settingJudgePrompt:           "test prompt",
		settingJudgeTimeoutSecs:      "5",
		settingJudgeFailAction:       "ask",
		settingJudgeAskTimeoutSecs:   "300",
		settingJudgeAskTimeoutAction: "deny",
	} {
		if err := d.SetSetting(key, value); err != nil {
			t.Fatal(err)
		}
	}
	ic.SetReviewer(func(context.Context, int64, string, ReviewInput) (Decision, error) {
		return Decision{Action: "allow", Message: "model allows"}, nil
	})
	judgeDec, ok := ic.Judge(context.Background(), "Bash", json.RawMessage(`{"command":"id"}`))
	if !ok || judgeDec.Action != "ask" || !judgeDec.NonDelegable || judgeDec.TimeoutAction != "deny" {
		t.Fatalf("paused judge decision = %+v ok=%v, want non-delegable deny timeout ask", judgeDec, ok)
	}
}

func TestRuleCacheTracksPolicyRevisionPG(t *testing.T) {
	d := targetTestDB(t)
	reader := New(d)
	unique := "cache revision marker " + strings.ReplaceAll(t.Name(), "/", "-")
	input := []byte(`{"command":"` + unique + `"}`)
	if _, ok := reader.Match("Bash", input); ok {
		t.Fatal("fixture marker unexpectedly matched before rule creation")
	}
	before := reader.CachePolicyRevision()
	rule, err := d.CreateInterceptRule("cache-test-"+unique, "tool_input", "string", unique, "ask", "test", "medium", 10, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM intercept_rules WHERE id=$1`, rule.ID) })
	dec, ok := reader.Match("Bash", input)
	if !ok || dec.RuleID != rule.ID {
		t.Fatalf("reader did not refresh after policy revision changed: %+v ok=%v", dec, ok)
	}
	if after := reader.CachePolicyRevision(); after <= before {
		t.Fatalf("cache revision %d did not advance past %d", after, before)
	}
}
