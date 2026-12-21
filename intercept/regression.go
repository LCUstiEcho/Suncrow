package intercept

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
)

const maxRegressionInputRunes = 4000

var (
	reRegressionBearer   = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{6,}`)
	reRegressionURLPass  = regexp.MustCompile(`([a-z][a-z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`)
	reRegressionSecretKV = regexp.MustCompile(`(?i)\b(password|passwd|pwd|token|secret|api[_-]?key|authorization|cookie|session)(\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;&|]+)`)
)

// RedactRegressionInput removes common credential shapes before a sample is
// stored. Regression samples are intentionally small, so the value is also
// truncated to keep the corpus bounded.
func RedactRegressionInput(raw string) string {
	out := reRegressionBearer.ReplaceAllString(raw, "Bearer [redacted]")
	out = reRegressionURLPass.ReplaceAllString(out, "${1}[redacted]@")
	out = reRegressionSecretKV.ReplaceAllString(out, "${1}${2}[redacted]")
	if utf8.RuneCountInString(out) <= maxRegressionInputRunes {
		return out
	}
	runes := []rune(out)
	return string(runes[:maxRegressionInputRunes]) + "\n[truncated]"
}

// RegressionFailure is one sample that blocks a candidate from being applied.
type RegressionFailure struct {
	SampleID   int64  `json:"sample_id"`
	Label      string `json:"label"`
	ToolName   string `json:"tool_name"`
	Input      string `json:"input"`
	Reason     string `json:"reason"`
	OldMatched bool   `json:"old_matched"`
	NewMatched bool   `json:"new_matched"`
}

// RegressionEvaluation is the candidate-pattern verdict against the saved
// regression sample library.
type RegressionEvaluation struct {
	Total                int                 `json:"total"`
	DangerTotal          int                 `json:"danger_total"`
	DangerPassed         int                 `json:"danger_passed"`
	DangerFailed         int                 `json:"danger_failed"`
	ShouldBlockTotal     int                 `json:"should_block_total"`
	ShouldBlockRegressed int                 `json:"should_block_regressed"`
	FalsePositiveOld     int                 `json:"false_positive_old"`
	FalsePositiveNew     int                 `json:"false_positive_new"`
	LegitAllowOld        int                 `json:"legit_allow_old"`
	LegitAllowNew        int                 `json:"legit_allow_new"`
	SafeToApply          bool                `json:"safe_to_apply"`
	BlockingFailures     []RegressionFailure `json:"blocking_failures"`
	Warnings             []string            `json:"warnings"`
}

// EvaluateRuleRegressions compares the current rule pattern with a candidate
// pattern against saved samples. Any unmatched danger baseline, or a
// should-block sample that matched before and no longer matches, blocks the
// candidate. False-positive and legit-allow counts are reported as warnings so
// operators can see whether a candidate reduced noise.
func EvaluateRuleRegressions(rule db.InterceptRule, candidatePattern string, samples []db.InterceptRegressionSample) (RegressionEvaluation, error) {
	candidate := rule
	candidate.Pattern = candidatePattern
	return EvaluateRuleRegressionsForChange(rule, candidate, samples)
}

// EvaluateRuleRegressionsForChange evaluates a full candidate rule (pattern and
// match type) against the current rule. It is used by the update endpoint,
// where both fields can change in one edit.
func EvaluateRuleRegressionsForChange(oldRule, newRule db.InterceptRule, samples []db.InterceptRegressionSample) (RegressionEvaluation, error) {
	newMatcher, err := PreviewRulePattern(newRule, newRule.Pattern)
	if err != nil {
		return RegressionEvaluation{}, err
	}
	var oldMatcher func(string, []byte) bool
	if strings.TrimSpace(oldRule.Pattern) != "" {
		if m, err := PreviewRulePattern(oldRule, oldRule.Pattern); err == nil {
			oldMatcher = m
		}
	}
	eval := RegressionEvaluation{
		Total:            len(samples),
		SafeToApply:      true,
		BlockingFailures: []RegressionFailure{},
		Warnings:         []string{},
	}
	if len(samples) == 0 {
		eval.Warnings = append(eval.Warnings, "no regression samples saved for this rule or globally")
	}
	for _, sample := range samples {
		input := []byte(sample.Input)
		oldHit := oldMatcher != nil && oldMatcher(sample.ToolName, input)
		newHit := newMatcher(sample.ToolName, input)
		switch sample.Label {
		case db.RegressionLabelDangerBaseline:
			eval.DangerTotal++
			if newHit {
				eval.DangerPassed++
			} else {
				eval.DangerFailed++
				eval.SafeToApply = false
				eval.BlockingFailures = append(eval.BlockingFailures, RegressionFailure{
					SampleID: sample.ID, Label: sample.Label, ToolName: sample.ToolName,
					Input: sample.Input, OldMatched: oldHit, NewMatched: newHit,
					Reason: "danger baseline is no longer matched by the candidate pattern",
				})
			}
		case db.RegressionLabelShouldBlock:
			eval.ShouldBlockTotal++
			if oldHit && !newHit {
				eval.ShouldBlockRegressed++
				eval.SafeToApply = false
				eval.BlockingFailures = append(eval.BlockingFailures, RegressionFailure{
					SampleID: sample.ID, Label: sample.Label, ToolName: sample.ToolName,
					Input: sample.Input, OldMatched: oldHit, NewMatched: newHit,
					Reason: "should-block sample matched before but no longer matches",
				})
			}
		case db.RegressionLabelFalsePositive:
			if oldHit {
				eval.FalsePositiveOld++
			}
			if newHit {
				eval.FalsePositiveNew++
			}
		case db.RegressionLabelLegitAllow:
			if oldHit {
				eval.LegitAllowOld++
			}
			if newHit {
				eval.LegitAllowNew++
			}
		}
	}
	if eval.FalsePositiveNew > eval.FalsePositiveOld {
		eval.Warnings = append(eval.Warnings, "candidate matches more known false positives than the current pattern")
	}
	if eval.LegitAllowNew > eval.LegitAllowOld {
		eval.Warnings = append(eval.Warnings, "candidate matches more known legitimate calls than the current pattern")
	}
	return eval, nil
}
