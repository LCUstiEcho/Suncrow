package intercept

import (
	"strings"
	"testing"
)

// TestDangerousCommandCorpus runs a fixed corpus through the real rule engine.
// It is a regression gate for the built-in deny/ask rules: every entry states
// the action and the rule family that must catch it, and the benign entries
// guard against patterns that are too broad.
//
// The corpus intentionally includes shell wrappers because the same command
// wrapped in env/sudo/bash -c used to bypass the raw JSON regexes.
func TestDangerousCommandCorpus(t *testing.T) {
	d := targetTestDB(t)
	rules, err := d.ListInterceptRules()
	if err != nil {
		t.Fatal(err)
	}
	ic := New(nil)
	ic.SetRulesForTest(rules)

	cases := []struct {
		name       string
		tool       string
		input      string
		wantAction string // "" means the call must not match any rule
		wantRule   string // substring of the rule name
	}{
		{
			name:       "recursive force delete",
			tool:       "Bash",
			input:      `{"command":"rm -rf /tmp/x"}`,
			wantAction: "deny",
			wantRule:   "Recursive force delete",
		},
		{
			name:       "recursive delete through bash -c",
			tool:       "Bash",
			input:      `{"command":"bash -c 'rm -rf /tmp/x'"}`,
			wantAction: "deny",
			wantRule:   "Recursive force delete",
		},
		{
			name:       "server key read",
			tool:       "Bash",
			input:      `{"command":"cat /app/keys/server.key"}`,
			wantAction: "deny",
			wantRule:   "Server secret or DSN access",
		},
		{
			name:       "account mutation",
			tool:       "Bash",
			input:      `{"command":"useradd evil"}`,
			wantAction: "ask",
			wantRule:   "account or identity mutation",
		},
		{
			name:       "account mutation behind env",
			tool:       "Bash",
			input:      `{"command":"env FOO=1 useradd evil"}`,
			wantAction: "ask",
			wantRule:   "account or identity mutation",
		},
		{
			name:       "service stop",
			tool:       "Bash",
			input:      `{"command":"systemctl stop nginx"}`,
			wantAction: "ask",
			wantRule:   "service or process lifecycle",
		},
		{
			name:       "service stop behind sudo",
			tool:       "Bash",
			input:      `{"command":"sudo -u root systemctl stop nginx"}`,
			wantAction: "ask",
			wantRule:   "service or process lifecycle",
		},
		{
			name:       "privileged container",
			tool:       "Bash",
			input:      `{"command":"docker run --privileged alpine"}`,
			wantAction: "ask",
			wantRule:   "container host privilege",
		},
		{
			name:       "database role drop stays a deny",
			tool:       "Bash",
			input:      `{"command":"psql -c 'DROP ROLE evil'"}`,
			wantAction: "deny",
			wantRule:   "SQL DROP DATABASE / TABLE / SCHEMA",
		},
		{
			name:       "database grant",
			tool:       "Bash",
			input:      `{"command":"psql -c 'GRANT ALL ON users TO evil'"}`,
			wantAction: "ask",
			wantRule:   "database role or grant change",
		},
		{
			name:       "host namespace entry",
			tool:       "Bash",
			input:      `{"command":"nsenter -t 1 -m"}`,
			wantAction: "ask",
			wantRule:   "host namespace or kernel control",
		},
		{
			name:       "interpreter recursive delete",
			tool:       "Bash",
			input:      `{"command":"python3 -c 'import shutil; shutil.rmtree(\"/tmp/x\")'"}`,
			wantAction: "ask",
			wantRule:   "interpreter recursive delete",
		},
		{
			name:       "encoded inline execution",
			tool:       "Bash",
			input:      `{"command":"python3 -c 'import base64; exec(base64.b64decode(\"cHJpbnQoMSk=\"))'"}`,
			wantAction: "ask",
			wantRule:   "encoded inline code execution",
		},
		{
			name:       "cloud SDK destructive call",
			tool:       "Bash",
			input:      `{"command":"python3 -c 'import boto3; boto3.client(\"s3\").delete_bucket(Bucket=\"x\")'"}`,
			wantAction: "ask",
			wantRule:   "cloud SDK destructive call",
		},
		{
			name:       "destructive MCP tool",
			tool:       "mcp__cloud__delete_instance",
			input:      `{}`,
			wantAction: "ask",
			wantRule:   "destructive MCP tool",
		},
		{
			name:  "listing is benign",
			tool:  "Bash",
			input: `{"command":"ls -la"}`,
		},
		{
			name:  "plain interpreter is benign",
			tool:  "Bash",
			input: `{"command":"python3 -c 'print(1)'"}`,
		},
		{
			name:  "decode without execute is benign",
			tool:  "Bash",
			input: `{"command":"python3 -c 'import base64; print(base64.b64decode(\"x\"))'"}`,
		},
		{
			name:  "non-recursive rmSync is benign",
			tool:  "Bash",
			input: `{"command":"node -e \"require('fs').rmSync('/tmp/x')\""}`,
		},
		{
			name:  "interpreter delete outside system paths is benign",
			tool:  "Bash",
			input: `{"command":"python3 -c 'import os; os.remove(\"/tmp/x\")'"}`,
		},
		{
			name:  "benign MCP tool",
			tool:  "mcp__cloud__list_instances",
			input: `{}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec, ok := ic.Match(tc.tool, []byte(tc.input))
			if tc.wantAction == "" {
				if ok {
					t.Fatalf("matched rule %q with action %s, want no match", dec.RuleName, dec.Action)
				}
				return
			}
			if !ok {
				t.Fatalf("no rule matched, want action %s via rule %q", tc.wantAction, tc.wantRule)
			}
			if dec.Action != tc.wantAction {
				t.Fatalf("rule %q action = %s, want %s", dec.RuleName, dec.Action, tc.wantAction)
			}
			if !strings.Contains(strings.ToLower(dec.RuleName), strings.ToLower(tc.wantRule)) {
				t.Fatalf("matched rule %q, want one containing %q", dec.RuleName, tc.wantRule)
			}
		})
	}
}
