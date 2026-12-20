package server

import (
	"fmt"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// TestRiskReviewRuleCalibrationSet is the deterministic 100-case evaluation
// set for the versioned rule engine. It locks the expected verdict, confidence
// band and recommended action for each rule family:
//   - high confidence is reserved for linked-finding coverage;
//   - exact-version CPE hits are likely_affected / medium / verify;
//   - wildcard and weak product matches need verification / low / verify.
func TestRiskReviewRuleCalibrationSet(t *testing.T) {
	type expectation struct {
		rule        string
		verdict     string
		confidence  string
		action      string
		missingSize int
	}
	cases := []expectation{
		{"exact_version_cpe", "likely_affected", "medium", "verify", 2},
		{"wildcard_cpe_without_version", "needs_verification", "low", "verify", 1},
		{"weak_product_match", "needs_verification", "low", "verify", 2},
		{"linked_finding_open", "already_covered", "high", "link_finding", 0},
		{"linked_finding_resolved", "already_covered", "high", "close", 0},
	}
	total := 0
	for _, want := range cases {
		family := want.rule
		for i := 0; i < 20; i++ {
			facts := ruleTestFacts()
			facts.MatchID = int64(1000 + total)
			facts.CVEID = fmt.Sprintf("CVE-2099-%04d", total)
			switch want.rule {
			case "exact_version_cpe":
				facts.MatchReasons = []string{"cpe_exact_version"}
				facts.ServiceVersion = fmt.Sprintf("1.%d.0", i)
			case "wildcard_cpe_without_version":
				facts.MatchReasons = []string{"cpe_product_wildcard"}
				facts.ServiceVersion = ""
			case "weak_product_match":
				facts.MatchReasons = []string{"product_token_fallback"}
				facts.ServiceVersion = ""
			case "linked_finding_open":
				facts.LinkedFindings = []db.RiskReviewFindingFact{{
					ID: int64(100 + i), Status: []string{"pending", "in_progress", "confirmed"}[i%3], Severity: "high",
				}}
			case "linked_finding_resolved":
				facts.LinkedFindings = []db.RiskReviewFindingFact{{
					ID: int64(200 + i), Status: []string{"resolved", "fixed", "risk_accepted"}[i%3], Severity: "medium",
				}}
			}
			got := evaluateRiskReviewRules(facts)
			if got == nil {
				t.Fatalf("%s[%d]: expected rule suggestion", family, i)
			}
			if got.RuleID != want.rule || got.Verdict != want.verdict ||
				got.Confidence != want.confidence || got.RecommendedAction != want.action {
				t.Fatalf("%s[%d]: got %+v want rule=%s verdict=%s confidence=%s action=%s",
					family, i, got, want.rule, want.verdict, want.confidence, want.action)
			}
			if len(got.MissingEvidence) != want.missingSize || len(got.Citations) == 0 || got.ReasonCode == "" {
				t.Fatalf("%s[%d]: evidence/citations incomplete: %+v", family, i, got)
			}
			if got.Verdict == "likely_not_applicable" {
				t.Fatalf("%s[%d]: rule engine must not emit negative verdicts", family, i)
			}
			total++
		}
	}
	if total != 100 {
		t.Fatalf("evaluation set has %d cases, want 100", total)
	}
}
