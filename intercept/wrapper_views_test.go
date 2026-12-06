package intercept

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// accountRule mirrors the shape of db.accountMutationPattern: the dangerous
// program is matched only at the start of a command field or after a shell
// separator. A wrapper would hide it from the raw input.
const accountRule = `(?i)(?:"(?:command|text|paste)"\s*:\s*"|;\s*|&&\s*|\|\|\s*|\|\s*|\\n\s*)(?:/usr/(?:local/)?s?bin/|/s?bin/)?(?:sudo\s+)?(?:/usr/(?:local/)?s?bin/|/s?bin/)?(?:useradd|usermod|passwd|visudo)\b`

// A deny or ask text rule meets the command after known wrappers are stripped
// and after eval / shell -c / find -exec payloads are read, so "env FOO=1
// useradd" cannot hide the account change from the rule.
func TestTextRulesSeeWrappedCommands(t *testing.T) {
	for _, action := range []string{"deny", "ask"} {
		ic := New(nil)
		ic.SetRulesForTest([]db.InterceptRule{{
			ID: 1, Name: "account", Enabled: true, Priority: 100,
			MatchTarget: "tool_input", MatchType: "regex", Pattern: accountRule, Action: action,
		}})
		for _, cmd := range []string{
			`useradd -m alice`,
			`env FOO=1 useradd -m alice`,
			`sudo -u root env FOO=1 useradd -m alice`,
			`timeout 30 useradd -m alice`,
			`nohup usermod -aG sudo alice`,
			`xargs -n1 useradd`,
			`command useradd -m alice`,
			`bash -c 'useradd -m alice'`,
			`sh -lc "visudo"`,
			`eval 'useradd -m alice'`,
			`find . -exec useradd {} \;`,
			`flock /tmp/lock -c 'useradd -m alice'`,
		} {
			if _, ok := ic.Match("Bash", bashInput(cmd)); !ok {
				t.Errorf("%s rule missed wrapped command %q", action, cmd)
			}
		}
		for _, cmd := range []string{
			`echo useradd`,
			`grep useradd /var/log/auth.log`,
			`cat notes-about-usermod.txt`,
			`ls -la`,
		} {
			if _, ok := ic.Match("Bash", bashInput(cmd)); ok {
				t.Errorf("%s rule matched a mention, not a command: %q", action, cmd)
			}
		}
	}
}

// Allow rules stay on the text as written: an allow rule that only matches the
// unwrapped command must not be widened by the wrapper views.
func TestAllowRulesDoNotUseWrapperViews(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{{
		ID: 1, Name: "allow useradd", Enabled: true, Priority: 100,
		MatchTarget: "tool_input", MatchType: "regex", Pattern: `\{"command":"useradd`, Action: "allow",
	}})
	if dec, ok := ic.Match("Bash", bashInput(`env FOO=1 useradd -m alice`)); ok {
		t.Fatalf("allow rule matched the unwrapped view: %+v", dec)
	}
	if _, ok := ic.Match("Bash", bashInput(`useradd -m alice`)); !ok {
		t.Fatal("allow rule did not match the command as written")
	}
}

// MatchBlocking, used by the planner's target-only guard, sees the same
// wrapper-stripped deny and ask rules.
func TestMatchBlockingSeesWrappedCommands(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{{
		ID: 1, Name: "deny account", Enabled: true, Priority: 100,
		MatchTarget: "tool_input", MatchType: "regex", Pattern: accountRule, Action: "deny",
	}})
	dec, ok := ic.MatchBlocking("Bash", bashInput(`env FOO=1 useradd -m alice`))
	if !ok || dec.Action != "deny" || dec.RuleID != 1 {
		t.Fatalf("MatchBlocking = %+v, %v; want the deny on the unwrapped command", dec, ok)
	}
}

// Text rules are not limited to Bash. The V6 host namespace fallback uses this
// path so shell_open, shell_send and Monitor cannot bypass the argv-only rules.
func TestTextRulesApplyToShellTools(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{{
		ID: 1, Name: "host namespace", Enabled: true, Priority: 76,
		MatchTarget: "tool_input", MatchType: "regex", Pattern: `\bnsenter\b`, Action: "ask",
		TimeoutEnabled: true, TimeoutSeconds: 600, TimeoutAction: "deny",
	}})
	for _, tc := range []struct {
		tool  string
		input string
	}{
		{"shell_open", `{"command":"nsenter -t 1 -m -n id"}`},
		{"shell_send", `{"text":"sudo -u root nsenter -t 1 -m"}`},
		{"Monitor", `{"command":"unshare -m nsenter -t 1 -m"}`},
	} {
		dec, ok := ic.Match(tc.tool, []byte(tc.input))
		if !ok || dec.Action != "ask" || dec.RuleID != 1 {
			t.Errorf("%s: Match = %+v, %v; want the text ask", tc.tool, dec, ok)
		}
	}
}
