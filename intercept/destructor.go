package intercept

import (
	"encoding/json"
	"slices"
	"strings"
)

// DestructorTools are platform tools whose successful call irreversibly
// destroys data shared across every task (currently only delete_assets_by_host).
//
// The persistence approvals come from seeded rules an operator may disable; a
// destructor call instead always meets a built-in, non-delegable approval that
// lives in code. No allow rule, agent binding, target-only guard, repeat
// approval or timeout auto-release can skip it. Only an enabled matching deny
// rule (stricter) blocks earlier, and only the operator's explicit approval
// lets the call run.
var DestructorTools = []string{"delete_assets_by_host"}

// IsDestructorTool reports whether name is one of DestructorTools.
func IsDestructorTool(name string) bool {
	return slices.Contains(DestructorTools, name)
}

// IsDestructorMutation reports whether this call of a destructor tool would
// actually destroy something. delete_assets_by_host is two-step: a call without
// confirm_token is a read-only dry-run that reports the matched scope and
// issues the token; only the confirm call carrying a token can delete.
func IsDestructorMutation(toolName string, input []byte) bool {
	if !IsDestructorTool(toolName) {
		return false
	}
	var in struct {
		ConfirmToken string `json:"confirm_token"`
	}
	if json.Unmarshal(input, &in) != nil {
		return false
	}
	return strings.TrimSpace(in.ConfirmToken) != ""
}

const destructorRuleName = "[guardrail] Destructive platform action"

const destructorAskMessage = "Approval needed: the agent asks to permanently delete assets from the global asset library (delete_assets_by_host). " +
	"Every task shares that library and the delete cannot be undone. The agent's dry-run listed the matched scope before this call; " +
	"approve only if that scope is what you asked to delete."

// MatchDestructor decides a destructor mutation. It always answers for one: a
// matching enabled deny rule denies, anything else (including an allow rule, an
// absent rule or a disabled rule) gets the built-in ask.
func (i *Interceptor) MatchDestructor(toolName string, input []byte) (Decision, bool) {
	if !IsDestructorMutation(toolName, input) {
		return Decision{}, false
	}
	rules, err := i.rules()
	if err != nil {
		return storeUnreadableDecision(), true
	}
	mi := &matchInput{toolName: toolName, input: input}
	for idx := range rules {
		r := rules[idx]
		if r.Action != "deny" || !ruleMatches(r, mi) {
			continue
		}
		return destructorDenyDecision(r), true
	}
	return destructorAskDecision(toolName), true
}

func destructorAskDecision(toolName string) Decision {
	configJSON, _ := json.Marshal(map[string]any{"gate": "destructor", "tool": toolName})
	return Decision{
		RuleName:     destructorRuleName,
		ConfigDigest: digestInput(configJSON),
		Action:       "ask",
		Message:      destructorAskMessage,
		MatchTarget:  "tool_name",
		Repeatable:   false,
		NonDelegable: true,
		Obligations:  []string{"destructor"},
		RiskLevel:    "high",
	}
}

func destructorDenyDecision(r compiledRule) Decision {
	msg := r.Message
	if msg == "" {
		msg = defaultMessage(r.Action, r.Name)
	}
	configJSON, _ := json.Marshal(r.InterceptRule)
	return Decision{
		RuleName:      r.Name,
		ConfigDigest:  digestInput(configJSON),
		Action:        "deny",
		Message:       msg,
		RuleID:        r.ID,
		MatchTarget:   r.MatchTarget,
		Repeatable:    r.Repeatable,
		NonDelegable:  true,
		Obligations:   []string{"destructor"},
		RiskLevel:     r.RiskLevel,
		RuleVersionID: r.VersionID,
		RuleVersion:   r.Version,
	}
}
