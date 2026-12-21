package db

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestInterceptRuleVersioningPG(t *testing.T) {
	d := openTargetDB(t)
	if d == nil {
		t.Skip("PostgreSQL unavailable")
	}
	marker := fmt.Sprintf("policy-version-test-%d", time.Now().UnixNano())
	rev0, err := d.GetPolicyRevision()
	if err != nil {
		t.Fatal(err)
	}
	rule, err := d.CreateInterceptRule(marker, "tool_input", "string", marker, "ask", "v1", "medium", 10, true, false, 0, "deny",
		RuleChange{Actor: "tester", Reason: "create test rule"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_rules WHERE id=$1`, rule.ID)
	})
	if rule.Version != 1 || rule.VersionID == 0 {
		t.Fatalf("new rule version = %d id=%d, want 1 and non-zero", rule.Version, rule.VersionID)
	}
	rev1, _ := d.GetPolicyRevision()
	if rev1 <= rev0 {
		t.Fatalf("create did not advance policy revision: %d -> %d", rev0, rev1)
	}

	updated, err := d.UpdateInterceptRuleChecked(rule.ID, marker, "tool_input", "string", marker+"-v2", "ask", "v2", "medium", 10, true, false, 0, "deny", 1,
		RuleChange{Actor: "tester", Reason: "narrow pattern"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || updated.Pattern != marker+"-v2" {
		t.Fatalf("updated rule = %+v", updated)
	}
	if _, err := d.UpdateInterceptRuleChecked(rule.ID, marker, "tool_input", "string", marker+"-v3", "ask", "v3", "medium", 10, true, false, 0, "deny", 1,
		RuleChange{Actor: "tester", Reason: "stale edit"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale expected_version must fail with ErrNoRows, got %v", err)
	}

	versions, err := d.ListInterceptRuleVersions(rule.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) < 2 {
		t.Fatalf("expected at least 2 versions, got %d", len(versions))
	}
	latest := versions[0]
	if latest.Event != "update" || latest.Actor != "tester" || latest.Reason != "narrow pattern" {
		t.Fatalf("latest version metadata = %+v", latest)
	}

	pendingID, err := d.CreateInterceptPending(rule.ID, 0, marker, "agent", "Bash", []byte(`{"command":"id"}`), "ask")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM intercept_pending WHERE id=$1`, pendingID) })
	pending, err := d.GetInterceptPending(pendingID)
	if err != nil {
		t.Fatal(err)
	}
	if pending.PolicyRevision == nil || pending.RuleVersionID == nil || pending.RuleVersion == nil {
		t.Fatalf("pending did not capture policy/version: %+v", pending)
	}
	if *pending.RuleVersionID != updated.VersionID || *pending.RuleVersion != 2 {
		t.Fatalf("pending version = %d/%d, want 2/%d", *pending.RuleVersion, *pending.RuleVersionID, updated.VersionID)
	}

	restored, err := d.RestoreInterceptRuleVersion(rule.ID, rule.VersionID, updated.Version,
		RuleChange{Actor: "tester", Reason: "rollback test"})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Pattern != marker || restored.Version != 3 {
		t.Fatalf("rollback result = %+v, want original pattern as version 3", restored)
	}

	if err := d.ToggleInterceptRule(rule.ID, false, RuleChange{Actor: "tester", Reason: "disable"}); err != nil {
		t.Fatal(err)
	}
	versions, err = d.ListInterceptRuleVersions(rule.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if versions[0].Event != "toggle" {
		t.Fatalf("toggle event = %q, want toggle", versions[0].Event)
	}
}

func TestRawRuleInsertIsVersionedPG(t *testing.T) {
	d := openTargetDB(t)
	if d == nil {
		t.Skip("PostgreSQL unavailable")
	}
	marker := fmt.Sprintf("raw-policy-insert-%d", time.Now().UnixNano())
	var id int64
	if err := d.QueryRow(`INSERT INTO intercept_rules(name, match_target, match_type, pattern, action)
		VALUES ($1, 'tool_input', 'string', $1, 'ask') RETURNING id`, marker).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM intercept_rules WHERE id=$1`, id) })
	var versions int
	if err := d.QueryRow(`SELECT count(*) FROM intercept_rule_versions WHERE rule_id=$1`, id).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if versions != 1 {
		t.Fatalf("raw insert produced %d version rows, want 1", versions)
	}
}
