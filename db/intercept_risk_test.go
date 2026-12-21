package db

import (
	"fmt"
	"testing"
	"time"
)

func TestInterceptRuleRiskLevelsAreValid(t *testing.T) {
	valid := map[string]bool{"critical": true, "high": true, "medium": true, "low": true}
	for name, level := range interceptRuleRiskLevels {
		if !valid[level] {
			t.Errorf("%s: invalid risk level %q", name, level)
		}
	}
}

func TestInterceptRuleRiskLevelCRUDAndBackfill(t *testing.T) {
	d := openTargetDB(t)
	marker := fmt.Sprintf("risk test %d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM intercept_rules WHERE name LIKE $1`, marker+"%") })

	mk := func(suffix, risk string) InterceptRule {
		t.Helper()
		r, err := d.CreateInterceptRule(marker+suffix, "tool_name", "string", "Bash", "ask", "", risk, 1, true, false, 0, "deny")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if got := mk("-explicit", "critical").RiskLevel; got != "critical" {
		t.Errorf("create risk_level=%q, want critical", got)
	}
	empty := mk("-empty", "")
	if empty.RiskLevel != "medium" {
		t.Errorf("create with empty risk_level=%q, want medium", empty.RiskLevel)
	}
	updated, err := d.UpdateInterceptRule(empty.ID, empty.Name, empty.MatchTarget, empty.MatchType, empty.Pattern, empty.Action, empty.Message, "low", empty.Priority, empty.Enabled, empty.TimeoutEnabled, empty.TimeoutSeconds, empty.TimeoutAction)
	if err != nil {
		t.Fatal(err)
	}
	if updated.RiskLevel != "low" {
		t.Errorf("update risk_level=%q, want low", updated.RiskLevel)
	}

	// A row with no level is filled by the startup backfill: seeded names get
	// their mapped level, everything else defaults to medium. A level the
	// operator set is never overwritten.
	unset := mk("-unset", "high")
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='' WHERE id=$1`, unset.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='' WHERE name=$1`, "[built-in] Recursive force delete rm -rf"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`UPDATE intercept_rules SET risk_level=$1 WHERE name=$2`, "critical", "[built-in] Recursive force delete rm -rf")
	})
	if err := d.backfillInterceptRiskLevels(); err != nil {
		t.Fatal(err)
	}
	levelOf := func(id int64) string {
		t.Helper()
		var level string
		if err := d.QueryRow(`SELECT risk_level FROM intercept_rules WHERE id=$1`, id).Scan(&level); err != nil {
			t.Fatal(err)
		}
		return level
	}
	if got := levelOf(unset.ID); got != "medium" {
		t.Errorf("unknown rule backfilled to %q, want medium", got)
	}
	if got := levelOf(empty.ID); got != "low" {
		t.Errorf("operator-set level was overwritten: %q", got)
	}
	var builtin string
	if err := d.QueryRow(`SELECT risk_level FROM intercept_rules WHERE name=$1`, "[built-in] Recursive force delete rm -rf").Scan(&builtin); err != nil {
		t.Fatal(err)
	}
	if builtin != "critical" {
		t.Errorf("seeded rule backfilled to %q, want critical", builtin)
	}
}

func TestSeedInterceptRiskLevelsV17(t *testing.T) {
	d := openTargetDB(t)
	const installName = "[guardrail] Install from a target path or index"
	const mcpName = "[guardrail] Destructive MCP tool"
	t.Cleanup(func() {
		_, _ = d.Exec(`UPDATE intercept_rules SET risk_level='medium' WHERE name=$1`, installName)
		_, _ = d.Exec(`UPDATE intercept_rules SET risk_level='critical' WHERE name=$1`, mcpName)
		_, _ = d.Exec(`DELETE FROM settings WHERE key='intercept_risk_levels_v17'`)
		_ = d.seedInterceptRiskLevelsV17()
	})
	levelOf := func(name string) string {
		t.Helper()
		var level string
		if err := d.QueryRow(`SELECT risk_level FROM intercept_rules WHERE name=$1`, name).Scan(&level); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return level
	}
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='medium' WHERE name=$1`, installName); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='low' WHERE name=$1`, mcpName); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM settings WHERE key='intercept_risk_levels_v17'`); err != nil {
		t.Fatal(err)
	}
	if err := d.seedInterceptRiskLevelsV17(); err != nil {
		t.Fatal(err)
	}
	if got := levelOf(installName); got != "high" {
		t.Errorf("old default level was not corrected: %q", got)
	}
	if got := levelOf(mcpName); got != "low" {
		t.Errorf("operator-set level was overwritten: %q", got)
	}
	// Once the seed is marked done, a later change to the row is left alone.
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='medium' WHERE name=$1`, installName); err != nil {
		t.Fatal(err)
	}
	if err := d.seedInterceptRiskLevelsV17(); err != nil {
		t.Fatal(err)
	}
	if got := levelOf(installName); got != "medium" {
		t.Errorf("completed seed re-applied to a changed row: %q", got)
	}
}
