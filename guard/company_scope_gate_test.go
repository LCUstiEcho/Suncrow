package guard

import "testing"

// The company scope gate is code-owned: even when add_company_scope enters the
// ordinary rule pass and a high-priority allow rule matches the confirming
// call, both the full guard and the target-only guard still wait for the
// operator. A dry-run (no confirm_token) is read-only and raises no approval.
func TestCompanyScopeConfirmCannotBeAllowedByRule(t *testing.T) {
	g := newGateDB(t)
	prev, had, err := g.d.GetSetting("intercept_enabled_tools")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if had {
			_ = g.d.SetSetting("intercept_enabled_tools", prev)
		} else {
			_, _ = g.d.Exec(`DELETE FROM settings WHERE key='intercept_enabled_tools'`)
		}
		g.ic.Invalidate()
	})
	enabled, err := g.ic.GetEnabledTools()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.ic.SetEnabledTools(append(enabled, "add_company_scope")); err != nil {
		t.Fatal(err)
	}
	allow, err := g.d.CreateInterceptRule("allow add_company_scope", "tool_name", "regex",
		`^add_company_scope$`, "allow", "", "medium", 1000000, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.d.DeleteInterceptRule(allow.ID) })
	g.ic.Invalidate()

	const confirmInput = `{"company":"Gate Co","scope":"gate.example","reason":"whois","confirm_token":"tok-from-dry-run"}`
	const dryRunInput = `{"company":"Gate Co","scope":"gate.example","reason":"whois"}`
	guards := map[string]*Guard{
		"full guard":        NewWithInterceptor(g.ic),
		"target-only guard": NewTargetOnly(g.ic),
	}
	for name, gu := range guards {
		ctx := g.ctx(false, 0)

		ch := call(gu, ctx, "add_company_scope", confirmInput)
		row := g.onePending(ch)
		g.decide(row.id, true)
		if r := g.result(ch); r.block {
			t.Fatalf("%s: operator-approved company scope confirm was blocked: %s", name, r.msg)
		}

		ch2 := call(gu, ctx, "add_company_scope", confirmInput)
		g.decide(g.onePending(ch2).id, false)
		if r := g.result(ch2); !r.block {
			t.Fatalf("%s: operator denial did not block the company scope confirm", name)
		}

		ch3 := call(gu, ctx, "add_company_scope", dryRunInput)
		if r := g.result(ch3); r.block {
			t.Fatalf("%s: dry-run was blocked: %s", name, r.msg)
		}
		if open := g.pending(); len(open) != 0 {
			t.Fatalf("%s: dry-run left open approvals: %+v", name, open)
		}
	}
}
