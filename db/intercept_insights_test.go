package db

import (
	"fmt"
	"testing"
	"time"
)

func TestClassifyInterceptInsight(t *testing.T) {
	rate := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		in   InterceptRuleInsight
		want string
	}{
		{"no hits", InterceptRuleInsight{}, "idle"},
		{"high approval ratio", InterceptRuleInsight{Hits: 5, Allowed: 5, ApprovalRate: rate(100)}, "noisy"},
		{"mostly denied", InterceptRuleInsight{Hits: 5, Allowed: 1, Denied: 4, ApprovalRate: rate(20)}, "strict"},
		{"mixed", InterceptRuleInsight{Hits: 4, Allowed: 2, Denied: 2, ApprovalRate: rate(50)}, "active"},
		{"too few decisions", InterceptRuleInsight{Hits: 3, Allowed: 3, ApprovalRate: rate(100)}, "active"},
	}
	for _, tc := range cases {
		if got := ClassifyInterceptInsight(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGetInterceptInsightsPG(t *testing.T) {
	d := openTargetDB(t)
	if d == nil {
		t.Skip("PostgreSQL unavailable")
	}
	marker := fmt.Sprintf("insights-test-%d", time.Now().UnixNano())
	rule, err := d.CreateInterceptRule(marker, "tool_input", "string", marker, "ask", "test", "medium", 10, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id=$1`, marker)
		_, _ = d.Exec(`DELETE FROM intercept_rules WHERE id=$1`, rule.ID)
	})
	for i := 0; i < 5; i++ {
		id, err := d.CreateInterceptPending(rule.ID, 0, marker, "test", "Bash", []byte(`{"command":"curl -s https://example.com 2>/dev/null"}`), "ask")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.DecideInterceptPending(id, "allowed"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`UPDATE intercept_pending SET decided_by='human' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.CreateAutoAllowedIntercept(rule.ID, 0, marker, "test", "Bash", []byte(`{"command":"curl -s https://example.com 2>/dev/null"}`), "repeat approval test"); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetInterceptInsights(7)
	if err != nil {
		t.Fatal(err)
	}
	var found *InterceptRuleInsight
	for i := range got.Rules {
		if got.Rules[i].RuleID == rule.ID {
			found = &got.Rules[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("rule %d missing from insights", rule.ID)
	}
	if found.Hits != 5 || found.Allowed != 5 || found.Recommendation != "noisy" {
		t.Fatalf("insight = %+v, want 5 hits, all allowed, noisy", *found)
	}
	if len(found.Samples) == 0 || found.Samples[0] == "" {
		t.Fatalf("samples = %#v, want at least one sample", found.Samples)
	}
	if len(found.SampleGroups) == 0 || found.SampleGroups[0].Count != 5 {
		t.Fatalf("sample groups = %#v, want one group with count 5", found.SampleGroups)
	}
}
