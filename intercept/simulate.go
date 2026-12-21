package intercept

import (
	"slices"
	"strings"
)

// SimulationMatch is one enabled rule that matched or may match a simulated
// call. Shadowed rules did match but did not decide the final static action.
type SimulationMatch struct {
	RuleID         int64  `json:"rule_id"`
	Name           string `json:"name"`
	Action         string `json:"action"`
	RiskLevel      string `json:"risk_level"`
	Priority       int    `json:"priority"`
	MatchTarget    string `json:"match_target"`
	MatchType      string `json:"match_type"`
	Pattern        string `json:"pattern"`
	Match          string `json:"match"`
	Effective      bool   `json:"effective"`
	Shadowed       bool   `json:"shadowed"`
	ShadowedBy     string `json:"shadowed_by,omitempty"`
	Reason         string `json:"reason,omitempty"`
	Repeatable     bool   `json:"repeatable"`
	TimeoutEnabled bool   `json:"timeout_enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	TimeoutAction  string `json:"timeout_action"`
	Version        int    `json:"version"`
}

// SimulationDecision is the static verdict produced by the same rule selection
// logic used by Match. Runtime gates and the model judge are listed separately
// in Notes because their outcome depends on task state or external input.
type SimulationDecision struct {
	RuleID         int64    `json:"rule_id"`
	RuleName       string   `json:"rule_name"`
	Action         string   `json:"action"`
	RiskLevel      string   `json:"risk_level"`
	Message        string   `json:"message"`
	Obligations    []string `json:"obligations"`
	Repeatable     bool     `json:"repeatable"`
	NonDelegable   bool     `json:"non_delegable"`
	TimeoutEnabled bool     `json:"timeout_enabled"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	TimeoutAction  string   `json:"timeout_action"`
}

// SimulationResult explains every static match for a tool call.
type SimulationResult struct {
	ToolName    string              `json:"tool_name"`
	Input       string              `json:"input"`
	ToolEnabled bool                `json:"tool_enabled"`
	Matches     []SimulationMatch   `json:"matches"`
	Decision    *SimulationDecision `json:"decision,omitempty"`
	Notes       []string            `json:"notes"`
}

// Simulate evaluates all enabled static rules against a call without executing
// or approving anything. It mirrors Match's priority, argvPossible and
// deny-overrides-ask rules, and reports shadowed matches plus stateful gates
// that cannot be determined statically.
func (i *Interceptor) Simulate(toolName string, input []byte) (SimulationResult, error) {
	res := SimulationResult{
		ToolName: toolName,
		Input:    string(input),
		Matches:  []SimulationMatch{},
		Notes:    []string{},
	}
	res.ToolEnabled = i.IsToolEnabled(toolName)
	rules, err := i.rules()
	if err != nil {
		return res, err
	}
	if !res.ToolEnabled {
		res.Notes = append(res.Notes, "tool is not in the intercept enabled-tools set; configured rules do not apply")
		return res, nil
	}
	mi := &matchInput{toolName: toolName, input: input}
	type hit struct {
		rule  compiledRule
		match argvMatch
	}
	hits := make([]hit, 0, len(rules))
	hasAPIDocsRule := false
	for _, rule := range rules {
		if rule.MatchTarget == APIDocsMatchTarget {
			hasAPIDocsRule = true
			continue
		}
		match := ruleMatch(rule, mi)
		if match == argvMatched || match == argvPossible {
			hits = append(hits, hit{rule: rule, match: match})
		}
	}
	winner := -1
	possible := -1
	for index, h := range hits {
		if h.match == argvPossible && possible == -1 {
			possible = index
		}
		if h.match == argvMatched && (possible == -1 || h.rule.Action == "deny") {
			winner = index
			break
		}
	}
	if winner == -1 && possible != -1 {
		winner = possible
	}
	winnerName := ""
	if winner >= 0 {
		winnerName = hits[winner].rule.Name
	}
	final := Decision{}
	if winner >= 0 {
		if hits[winner].match == argvPossible {
			final = possibleArgvDecision(hits[winner].rule)
		} else {
			final = ruleDecisionFor(hits[winner].rule)
		}
	}
	for index, h := range hits {
		item := SimulationMatch{
			RuleID:         h.rule.ID,
			Name:           h.rule.Name,
			Action:         h.rule.Action,
			RiskLevel:      h.rule.RiskLevel,
			Priority:       h.rule.Priority,
			MatchTarget:    h.rule.MatchTarget,
			MatchType:      h.rule.MatchType,
			Pattern:        h.rule.Pattern,
			Match:          "matched",
			Effective:      index == winner,
			Shadowed:       index != winner,
			ShadowedBy:     winnerName,
			Repeatable:     h.rule.Repeatable,
			TimeoutEnabled: h.rule.TimeoutEnabled,
			TimeoutSeconds: h.rule.TimeoutSeconds,
			TimeoutAction:  h.rule.TimeoutAction,
			Version:        h.rule.Version,
		}
		if h.match == argvPossible {
			item.Match = "possible"
			item.Reason = "argv candidate depends on runtime command structure (argv possible)"
		}
		if index != winner {
			if winner < 0 {
				item.ShadowedBy = ""
			} else if h.rule.Action != "deny" && hits[winner].match == argvPossible && h.match == argvMatched {
				item.Reason = "a possible-argv ask takes precedence over a non-deny match"
			} else {
				item.Reason = "lower priority or overridden by a stricter match"
			}
		}
		res.Matches = append(res.Matches, item)
	}
	if winner >= 0 {
		obligations := append([]string(nil), final.Obligations...)
		if obligations == nil {
			obligations = []string{}
		}
		res.Decision = &SimulationDecision{
			RuleID:         final.RuleID,
			RuleName:       final.RuleName,
			Action:         final.Action,
			RiskLevel:      final.RiskLevel,
			Message:        final.Message,
			Obligations:    obligations,
			Repeatable:     final.Repeatable,
			NonDelegable:   final.NonDelegable,
			TimeoutEnabled: final.TimeoutEnabled,
			TimeoutSeconds: final.TimeoutSeconds,
			TimeoutAction:  final.TimeoutAction,
		}
	} else {
		res.Notes = append(res.Notes,
			"no static rule matched; the runtime may fall through to target gates, the API-docs gate, LLM judge, planner or default policy")
	}
	if hasAPIDocsRule {
		res.Notes = append(res.Notes,
			"stateful api_docs rule(s) are not simulated: they depend on task API-documentation visits, request URL and write method")
	}
	if len(final.Obligations) > 0 && !slices.Equal(final.Obligations, []string{"argv_possible"}) {
		res.Notes = append(res.Notes, "runtime obligations: "+strings.Join(final.Obligations, ", "))
	}
	return res, nil
}
