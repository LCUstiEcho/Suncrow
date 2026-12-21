package intercept

import (
	"errors"

	"github.com/LCUstiEcho/suncrow/db"
)

// PreviewRulePattern compiles a candidate pattern with the same rule compiler
// and matcher used at runtime, returning a predicate over (toolName, input).
// It does not persist or apply anything.
func PreviewRulePattern(rule db.InterceptRule, pattern string) (func(toolName string, input []byte) bool, error) {
	if pattern == "" {
		return nil, errors.New("pattern cannot be empty")
	}
	if rule.MatchTarget == APIDocsMatchTarget {
		return nil, errors.New("preview is not supported for API documentation rules")
	}
	switch rule.MatchType {
	case "string", "regex", "argv":
	default:
		return nil, errors.New("unsupported match type")
	}
	candidate := rule
	candidate.Pattern = pattern
	cr, ok := compileRule(candidate)
	if !ok {
		return nil, errors.New("pattern does not compile")
	}
	return func(toolName string, input []byte) bool {
		return ruleMatches(cr, &matchInput{toolName: toolName, input: input})
	}, nil
}
