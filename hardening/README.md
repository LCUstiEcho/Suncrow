# hardening — operator approval for third-party code

Opt-in intercept rules that pause the agent and ask the operator before it
**acquires** third-party code — downloads from code/exploit hosts, `git clone`,
package installs, and remote content piped straight into a shell — plus a
`third-party-code-review` skill that tells the agent to hash, blocklist-check,
read and summarize the code before running it.

These rules are **not** seeded by the application; nothing changes until you
apply them. Code the agent writes itself is not gated — only the point where
untrusted code enters.

Apply (idempotent; restarts the `suncrow` service so the interceptor reloads its
rule cache):

    ./hardening/apply-intercept-rules.sh

Requests show up under Intercept → pending in the console. With no decision in
30 minutes the request is denied (the agent gets the refusal and takes another
path). Change the timeout or action in the console or in `intercept-rules.sql`.

## Rule activity

The built-in and hardening rules both write to `intercept_pending`, so their
hit and approval rates can be reviewed without changing the rules:

    ./hardening/intercept-stats.sh        # last 7 days
    ./hardening/intercept-stats.sh 30     # last 30 days

The output lists every rule with hits plus all `[built-in]`/`[guardrail]` approval rules
(including zero-hit V7 rules), then prints an overall summary and a V7-only
summary. `approved_pct` is the share of decided approvals the operator allowed;
for an `ask` rule it is the best available false-positive proxy. A high rate
means the rule is noisy and should be reviewed; a rule with zero hits over a
long window may be redundant or not reachable by the current tools.

The prompt-source section separates standalone rule asks, target-gate asks and
merged asks. A merged ask is one row that answers both a rule and a target, so
it is one click, not two. The target-gate section groups outcomes by reason:
`approval: no_pin` means the task scope did not cover that host/port, and
`approval: new_ip` means an approved pin no longer covered the resolved
addresses. A large target-only count points to task scope, not rule noise.

## What this is and is not

- **Priority.** The rules are priority 70-71, **below** the built-in destructive
  denies (80/90/100). `intercept.Match` returns the first rule in priority-DESC
  order, so a command that is also destructive (e.g. `pip install x && curl -X
  DELETE ...`) still hits the built-in DELETE deny first instead of being
  downgraded to an approval.
- **Tripwire, not a boundary.** The regexes match the raw `tool_input` JSON on a
  best effort. They have bypasses and false positives — listed in
  `skills/third-party-code-review/SKILL.md`. The real control is the human
  decision on what they catch; the skill is what makes the agent behave when they
  do not.
- **Key/DSN deny lives in the platform guardrail.** Reading `/app/keys/*`,
  `/proc/<pid>/environ`, or the DSN is a `deny` in
  `[guardrail] Server secret or DSN access`. It is intentionally not duplicated
  in this package: the guardrail rule is priority 95, so a copy at 72 would
  never match. The SHA-256 blocklist and the rest are agent discipline.
- **Target-only mode.** The planner and main agent now apply operator `deny` and
  `ask` rules, so these acquisition approvals also apply there; the key/DSN deny
  comes from the guardrail rule. Their target-only guard still ignores `allow`
  rules and the judge; the skill remains the behavioural layer.

## Tests

`hardening/rulecheck_test.go` parses the `[hardening]` rules straight from
`intercept-rules.sql`, runs them through `intercept.Match` (Go RE2), and
asserts the positive matches, closed bypasses, documented open bypasses/false
positives, and priority precedence below the built-in destructive denies:

    go test -v ./hardening
