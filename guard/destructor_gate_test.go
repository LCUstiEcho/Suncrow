package guard

import "testing"

// The destructor gate is code-owned: even when delete_assets_by_host enters the
// ordinary rule pass and a high-priority allow rule matches the confirm call,
// both the full guard and the target-only guard still wait for the operator.
func TestDestructorConfirmCannotBeAllowedByRule(t *testing.T) {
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
	if err := g.ic.SetEnabledTools(append(enabled, "delete_assets_by_host")); err != nil {
		t.Fatal(err)
	}
	allow, err := g.d.CreateInterceptRule("allow delete_assets_by_host", "tool_name", "regex",
		`^delete_assets_by_host$`, "allow", "", "medium", 1000000, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.d.DeleteInterceptRule(allow.ID) })
	g.ic.Invalidate()

	const confirmInput = `{"host":"destruct.example","confirm_token":"tok-from-dry-run"}`
	guards := map[string]*Guard{
		"full guard":        NewWithInterceptor(g.ic),
		"target-only guard": NewTargetOnly(g.ic),
	}
	for name, gu := range guards {
		ctx := g.ctx(false, 0)

		ch := call(gu, ctx, "delete_assets_by_host", confirmInput)
		row := g.onePending(ch)
		g.decide(row.id, true)
		if r := g.result(ch); r.block {
			t.Fatalf("%s: operator-approved destructor confirm was blocked: %s", name, r.msg)
		}

		ch2 := call(gu, ctx, "delete_assets_by_host", confirmInput)
		g.decide(g.onePending(ch2).id, false)
		if r := g.result(ch2); !r.block {
			t.Fatalf("%s: operator denial did not block the destructor confirm", name)
		}

		// A dry-run (no confirm_token) is read-only: no approval is raised.
		ch3 := call(gu, ctx, "delete_assets_by_host", `{"host":"destruct.example"}`)
		if r := g.result(ch3); r.block {
			t.Fatalf("%s: dry-run was blocked: %s", name, r.msg)
		}
		if open := g.pending(); len(open) != 0 {
			t.Fatalf("%s: dry-run left open approvals: %+v", name, open)
		}
	}
}
