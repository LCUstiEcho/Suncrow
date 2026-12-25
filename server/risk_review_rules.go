package server

import (
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// riskRuleSuggestion is the pure output of the deterministic rule engine.
type riskRuleSuggestion struct {
	RuleID            string
	Verdict           string
	Confidence        string
	RecommendedAction string
	ReasonCode        string
	MissingEvidence   []string
	Citations         []db.RiskReviewCitation
}

func isOpenFindingStatus(status string) bool {
	switch status {
	case "pending", "in_progress", "confirmed":
		return true
	}
	return false
}

func isResolvedFindingStatus(status string) bool {
	switch status {
	case "resolved", "fixed", "risk_accepted":
		return true
	}
	return false
}

func hasWildcardCPEReason(reasons []string) bool {
	for _, reason := range reasons {
		if strings.HasPrefix(reason, "cpe_") && strings.HasSuffix(reason, "_wildcard") {
			return true
		}
	}
	return false
}

func hasCPEReason(reasons []string) bool {
	for _, reason := range reasons {
		if strings.HasPrefix(reason, "cpe_") {
			return true
		}
	}
	return false
}

func hasMatchReason(reasons []string, target string) bool {
	for _, reason := range reasons {
		if reason == target {
			return true
		}
	}
	return false
}

func findingCitation(id int64) db.RiskReviewCitation {
	return db.RiskReviewCitation{Kind: "finding", Ref: db.RiskReviewRef(strconv.FormatInt(id, 10))}
}

// evaluateRiskReviewRules runs the versioned rule set risk-review-rules-v2.
// It is pure: identical facts always produce the same suggestion. Rules never
// produce a negative (likely_not_applicable) verdict.
func evaluateRiskReviewRules(facts db.RiskReviewFacts) *riskRuleSuggestion {
	if !facts.Active {
		return nil
	}

	hasOpen := false
	resolvedCount := 0
	resolvedCitations := make([]db.RiskReviewCitation, 0, len(facts.LinkedFindings))
	for _, finding := range facts.LinkedFindings {
		if isOpenFindingStatus(finding.Status) {
			hasOpen = true
		}
		if isResolvedFindingStatus(finding.Status) {
			resolvedCount++
			resolvedCitations = append(resolvedCitations, findingCitation(finding.ID))
		}
	}
	if hasOpen {
		citations := make([]db.RiskReviewCitation, 0, len(facts.LinkedFindings))
		for _, finding := range facts.LinkedFindings {
			if isOpenFindingStatus(finding.Status) {
				citations = append(citations, findingCitation(finding.ID))
			}
		}
		return &riskRuleSuggestion{
			RuleID:            "linked_finding_open",
			Verdict:           "already_covered",
			Confidence:        "high",
			RecommendedAction: "link_finding",
			ReasonCode:        "linked_finding_open",
			MissingEvidence:   []string{},
			Citations:         citations,
		}
	}
	if len(facts.LinkedFindings) > 0 && resolvedCount == len(facts.LinkedFindings) {
		return &riskRuleSuggestion{
			RuleID:            "linked_finding_resolved",
			Verdict:           "already_covered",
			Confidence:        "high",
			RecommendedAction: "close",
			ReasonCode:        "linked_finding_resolved",
			MissingEvidence:   []string{},
			Citations:         resolvedCitations,
		}
	}

	reasonCitations := func() []db.RiskReviewCitation {
		out := make([]db.RiskReviewCitation, 0, len(facts.MatchReasons))
		for _, reason := range facts.MatchReasons {
			out = append(out, db.RiskReviewCitation{Kind: "match_reason", Ref: db.RiskReviewRef(reason)})
		}
		return out
	}

	for _, reason := range facts.MatchReasons {
		if reason == "cpe_exact_version" {
			citations := reasonCitations()
			citations = append(citations,
				db.RiskReviewCitation{Kind: "asset_field", Ref: "service_version"},
				db.RiskReviewCitation{Kind: "cve_field", Ref: "cpes"})
			return &riskRuleSuggestion{
				RuleID:            "exact_version_cpe",
				Verdict:           "likely_affected",
				Confidence:        "medium",
				RecommendedAction: "verify",
				ReasonCode:        "exact_version_cpe",
				MissingEvidence:   []string{"build", "patch_level"},
				Citations:         citations,
			}
		}
	}
	if hasWildcardCPEReason(facts.MatchReasons) && strings.TrimSpace(facts.ServiceVersion) == "" {
		citations := reasonCitations()
		citations = append(citations, db.RiskReviewCitation{Kind: "asset_field", Ref: "service_version"})
		return &riskRuleSuggestion{
			RuleID:            "wildcard_cpe_without_version",
			Verdict:           "needs_verification",
			Confidence:        "low",
			RecommendedAction: "verify",
			ReasonCode:        "wildcard_cpe_without_version",
			MissingEvidence:   []string{"version"},
			Citations:         citations,
		}
	}
	if !hasCPEReason(facts.MatchReasons) && hasMatchReason(facts.MatchReasons, "product_name_fingerprint") {
		citations := reasonCitations()
		citations = append(citations,
			db.RiskReviewCitation{Kind: "asset_field", Ref: "technologies"},
			db.RiskReviewCitation{Kind: "asset_field", Ref: "service_version"},
			db.RiskReviewCitation{Kind: "cve_field", Ref: "cpes"})
		return &riskRuleSuggestion{
			RuleID:            "product_fingerprint_without_version",
			Verdict:           "needs_verification",
			Confidence:        "low",
			RecommendedAction: "verify",
			ReasonCode:        "product_fingerprint_without_version",
			MissingEvidence:   []string{"version", "cpe"},
			Citations:         citations,
		}
	}
	if !hasCPEReason(facts.MatchReasons) && strings.Contains(strings.Join(facts.MatchReasons, ","), "product_token_fallback") {
		citations := reasonCitations()
		if len(citations) == 0 {
			citations = append(citations, db.RiskReviewCitation{Kind: "cve_field", Ref: "product"})
		}
		return &riskRuleSuggestion{
			RuleID:            "weak_product_match",
			Verdict:           "needs_verification",
			Confidence:        "low",
			RecommendedAction: "verify",
			ReasonCode:        "weak_product_match",
			MissingEvidence:   []string{"version", "cpe"},
			Citations:         citations,
		}
	}
	return nil
}

func riskRuleSuggestionInput(facts db.RiskReviewFacts, digest string, rule *riskRuleSuggestion) db.RiskReviewSuggestionInput {
	return db.RiskReviewSuggestionInput{
		MatchID:           facts.MatchID,
		FactsDigest:       digest,
		MatchRevision:     facts.Revision,
		Source:            db.RiskReviewSourceRule,
		RuleID:            rule.RuleID,
		RulesetVersion:    db.RiskReviewRulesetVersion,
		Verdict:           rule.Verdict,
		Confidence:        rule.Confidence,
		RecommendedAction: rule.RecommendedAction,
		ReasonCode:        rule.ReasonCode,
		MissingEvidence:   rule.MissingEvidence,
		Citations:         rule.Citations,
	}
}
