package intercept

import (
	"encoding/json"
	"slices"
	"strings"
)

// CompanyScopeWriteTools are platform tools that write the GLOBAL company
// scope shared by every task and conversation (currently only
// add_company_scope). A task-level agent that an operator explicitly bound to
// this tool must not change global company data silently: its confirming call
// always meets a built-in, non-delegable operator approval that lives in code
// (see §5.27). The platform manager (auto) applies the change directly and
// never passes a confirm_token, so it does not raise this gate.
//
// Like the destructor gate, no allow rule, agent binding, target-only guard,
// repeat approval or timeout auto-release can skip it. Only an enabled matching
// deny rule (stricter) blocks earlier.
var CompanyScopeWriteTools = []string{"add_company_scope"}

// IsCompanyScopeWriteTool reports whether name is one of CompanyScopeWriteTools.
func IsCompanyScopeWriteTool(name string) bool {
	return slices.Contains(CompanyScopeWriteTools, name)
}

// IsCompanyScopeWrite reports whether this call of a company-scope tool would
// actually write. add_company_scope is two-step for task-level agents: a call
// without confirm_token is a read-only dry-run that reports the impact and
// issues the token; only the confirm call carrying a token can write.
func IsCompanyScopeWrite(toolName string, input []byte) bool {
	if !IsCompanyScopeWriteTool(toolName) {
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

const companyScopeRuleName = "[guardrail] Global company scope write"

const companyScopeAskMessage = "Approval needed: the agent asks to write the GLOBAL company scope (add_company_scope). " +
	"Every task and conversation shares this company list: a new company may be created, an existing company's name/logo may be updated, " +
	"and scope rules are stored for review. Agent-written rules stay unapproved (approved_by_operator=false): they do NOT widen sandbox egress " +
	"or change asset attribution until an operator approves them in the Companies page. The agent's dry-run reported the exact impact before this call; " +
	"approve only if that change is intended."

// MatchCompanyScopeWrite decides a company-scope write. It always answers for
// one: a matching enabled deny rule denies, anything else (including an allow
// rule, an absent rule or a disabled rule) gets the built-in ask.
func (i *Interceptor) MatchCompanyScopeWrite(toolName string, input []byte) (Decision, bool) {
	if !IsCompanyScopeWrite(toolName, input) {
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
		return companyScopeDenyDecision(r), true
	}
	return companyScopeAskDecision(toolName), true
}

func companyScopeAskDecision(toolName string) Decision {
	configJSON, _ := json.Marshal(map[string]any{"gate": "company_scope", "tool": toolName})
	return Decision{
		RuleName:     companyScopeRuleName,
		ConfigDigest: digestInput(configJSON),
		Action:       "ask",
		Message:      companyScopeAskMessage,
		MatchTarget:  "tool_name",
		Repeatable:   false,
		NonDelegable: true,
		Obligations:  []string{"company_scope"},
		RiskLevel:    "high",
	}
}

func companyScopeDenyDecision(r compiledRule) Decision {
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
		Obligations:   []string{"company_scope"},
		RiskLevel:     r.RiskLevel,
		RuleVersionID: r.VersionID,
		RuleVersion:   r.Version,
	}
}
