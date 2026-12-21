package guard

import (
	"slices"
	"testing"

	"github.com/LCUstiEcho/suncrow/intercept"
)

func TestMergeAPIDocsObligationPreservesOrdinaryAsk(t *testing.T) {
	ordinary := intercept.Decision{
		Action: "ask", RuleID: 12, RuleName: "ordinary ask",
		Repeatable: true, Obligations: []string{"persistence"},
	}
	docs := intercept.Decision{
		Action: "ask", RuleID: 42, RuleName: "docs", NonDelegable: true,
		Obligations: []string{"api_docs"},
	}
	merged := mergeAPIDocsObligation(ordinary, docs)
	if merged.Action != "ask" || merged.RuleID != 12 {
		t.Fatalf("ordinary ask must remain the reported rule: %+v", merged)
	}
	if !merged.NonDelegable || merged.Repeatable {
		t.Fatalf("merged decision must not be delegable: %+v", merged)
	}
	if !slices.Contains(merged.Obligations, "persistence") || !slices.Contains(merged.Obligations, "api_docs") {
		t.Fatalf("obligations lost: %v", merged.Obligations)
	}
	again := mergeAPIDocsObligation(merged, docs)
	if len(again.Obligations) != 2 {
		t.Fatalf("obligations duplicated: %v", again.Obligations)
	}
}

func TestMergeAPIDocsObligationHonorsDeny(t *testing.T) {
	ordinary := intercept.Decision{Action: "ask", RuleID: 12, Repeatable: true}
	docsDeny := intercept.Decision{Action: "deny", RuleID: 42, NonDelegable: true}
	merged := mergeAPIDocsObligation(ordinary, docsDeny)
	if merged.Action != "deny" || merged.RuleID != 42 {
		t.Fatalf("docs deny must win: %+v", merged)
	}
}
