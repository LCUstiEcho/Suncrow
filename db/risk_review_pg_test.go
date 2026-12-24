package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRiskReviewFactsDigestStableAndFactScoped(t *testing.T) {
	base := RiskReviewFacts{
		MatchID: 1, CVEID: "CVE-2099-0001", AssetRefID: 2, Active: true,
		MatchReasons: []string{"cpe_exact_version"}, MatcherVersion: "risk-matcher-v1",
		EvidenceLevel: "fingerprint_matched", ExploitabilityState: "not_tested",
		TriageState: "pending_review", CVETitle: "t", CVEDescription: "d",
		Vendor: "v", Product: "p", Severity: "high", CVSS: 7.5, EPSS: 0.1,
		CPEs: []string{"cpe:b", "cpe:a"}, ServiceVersion: "1.2.3",
		Technologies: []string{"z", "a"}, LinkedFindings: []RiskReviewFindingFact{{ID: 9, Status: "confirmed", Severity: "high"}},
		RecentEvidence: []RiskReviewEvidenceFact{{Kind: "observation", ID: 5, Conclusion: "banner 1.2.3"}},
	}
	first := base.Digest()
	if first == "" {
		t.Fatal("empty digest")
	}
	again := base
	again.MatchReasons = []string{"cpe_exact_version"}
	again.CPEs = []string{"cpe:a", "cpe:b"}
	again.Technologies = []string{"a", "z"}
	if again.Digest() != first {
		t.Fatal("digest must not depend on array order")
	}
	// Version/prompt/model fields are not part of RiskReviewFacts and cannot
	// alter the digest; revision is deliberately excluded as well.
	sameRevision := base
	sameRevision.Revision = 42
	if sameRevision.Digest() != first {
		t.Fatal("revision must not change the digest")
	}
	for name, mutate := range map[string]func(*RiskReviewFacts){
		"description": func(f *RiskReviewFacts) { f.CVEDescription = "changed" },
		"reason":      func(f *RiskReviewFacts) { f.MatchReasons = []string{"product_token_fallback"} },
		"version":     func(f *RiskReviewFacts) { f.ServiceVersion = "1.2.4" },
		"finding":     func(f *RiskReviewFacts) { f.LinkedFindings[0].Status = "resolved" },
		"evidence":    func(f *RiskReviewFacts) { f.EvidenceLevel = "confirmed_present" },
	} {
		changed := base
		changed.LinkedFindings = append([]RiskReviewFindingFact(nil), base.LinkedFindings...)
		changed.RecentEvidence = append([]RiskReviewEvidenceFact(nil), base.RecentEvidence...)
		changed.MatchReasons = append([]string(nil), base.MatchReasons...)
		mutate(&changed)
		if changed.Digest() == first {
			t.Fatalf("%s change must alter the digest", name)
		}
	}
}

func TestRiskReviewRuleSuggestionAcceptDismissAndStale(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "review")
	store := d.RiskCalendar()
	ctx := context.Background()

	facts, err := store.RiskReviewFacts(ctx, []int64{f.matchID})
	if err != nil || len(facts) != 1 {
		t.Fatalf("facts: %v len=%d", err, len(facts))
	}
	digest := facts[0].Digest()
	if err := store.UpdateRiskReviewFactsSnapshot(ctx, f.matchID, digest); err != nil {
		t.Fatal(err)
	}
	saved, err := store.SaveRiskReviewSuggestion(ctx, RiskReviewSuggestionInput{
		MatchID: f.matchID, FactsDigest: digest, Source: RiskReviewSourceRule,
		RuleID: "exact_version_cpe", RulesetVersion: RiskReviewRulesetVersion,
		Verdict: "likely_affected", Confidence: "medium", RecommendedAction: "verify",
		ReasonCode: "exact_version_cpe",
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("queue: %v", err)
	}
	if page.Items[0].Review == nil || page.Items[0].Review.SuggestionID != saved.ID ||
		page.Items[0].Review.Stale || page.Items[0].RuleReview == nil {
		t.Fatalf("review brief = %+v rule=%+v", page.Items[0].Review, page.Items[0].RuleReview)
	}
	if page.Items[0].Review.Outdated {
		t.Fatal("fresh ruleset suggestion must not be outdated")
	}
	filtered, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, ReviewVerdict: "likely_affected"})
	if err != nil || filtered.Total != 1 {
		t.Fatalf("verdict filter total=%d err=%v", filtered.Total, err)
	}
	none, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, ReviewVerdict: "none"})
	if err != nil || none.Total != 0 {
		t.Fatalf("none filter total=%d err=%v", none.Total, err)
	}

	// Accepting with the same triage state only marks the suggestion accepted.
	before, err := store.GetMatch(ctx, f.matchID)
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.AcceptRiskReviewSuggestion(ctx, f.matchID, saved.ID, before.Match.Revision, "pending_review", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Transitioned {
		t.Fatal("same-state accept must not transition")
	}
	after, _ := store.GetMatch(ctx, f.matchID)
	if after.Match.Revision != before.Match.Revision || len(after.History) != len(before.History) {
		t.Fatalf("same-state accept changed revision/history: %d→%d history %d→%d",
			before.Match.Revision, after.Match.Revision, len(before.History), len(after.History))
	}
	// Terminal suggestion cannot be accepted again.
	if _, err := store.AcceptRiskReviewSuggestion(ctx, f.matchID, saved.ID, after.Match.Revision, "in_review", "x", nil); !errors.Is(err, ErrRiskReviewSuggestionState) {
		t.Fatalf("accept accepted suggestion err=%v", err)
	}
	// A second suggestion becomes stale as soon as facts change.
	second, err := store.SaveRiskReviewSuggestion(ctx, RiskReviewSuggestionInput{
		MatchID: f.matchID, FactsDigest: digest, Source: RiskReviewSourceRule,
		RuleID: "exact_version_cpe", RulesetVersion: RiskReviewRulesetVersion,
		Verdict: "likely_affected", Confidence: "medium", RecommendedAction: "verify",
		ReasonCode: "exact_version_cpe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE risk_intel_cves SET description='changed fact' WHERE cve_id=$1`, f.cveID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptRiskReviewSuggestion(ctx, f.matchID, second.ID, after.Match.Revision, "in_review", "reason", nil); !errors.Is(err, ErrRiskReviewSuggestionStale) {
		t.Fatalf("stale accept err=%v", err)
	}
	// List view still reports stale via the snapshot comparison.
	stalePage, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID})
	if err != nil || len(stalePage.Items) != 1 {
		t.Fatalf("stale queue: %v", err)
	}
	if stalePage.Items[0].Review != nil {
		t.Fatalf("stale rule suggestion must not be the effective review: %+v", stalePage.Items[0].Review)
	}
	if stalePage.Items[0].RuleReview == nil || !stalePage.Items[0].RuleReview.Stale {
		t.Fatalf("rule_review should expose stale state: %+v", stalePage.Items[0].RuleReview)
	}
	dismissTarget, err := store.SaveRiskReviewSuggestion(ctx, RiskReviewSuggestionInput{
		MatchID: f.matchID, FactsDigest: factsDigestOf(t, store, f.matchID), Source: RiskReviewSourceRule,
		RuleID: "exact_version_cpe", RulesetVersion: RiskReviewRulesetVersion,
		Verdict: "likely_affected", Confidence: "medium", RecommendedAction: "verify",
		ReasonCode: "exact_version_cpe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DismissRiskReviewSuggestion(ctx, f.matchID, dismissTarget.ID, nil, "no"); err != nil {
		t.Fatal(err)
	}
}

func factsDigestOf(t *testing.T, store *RiskCalendarStore, matchID int64) string {
	t.Helper()
	facts, err := store.RiskReviewFacts(context.Background(), []int64{matchID})
	if err != nil || len(facts) != 1 {
		t.Fatalf("facts: %v", err)
	}
	return facts[0].Digest()
}

func TestRiskReviewRuleAutoCloseAndReopenProvenance(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_auto"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "auto")
	store := d.RiskCalendar()
	ctx := context.Background()
	digest := factsDigestOf(t, store, f.matchID)
	saved, err := store.SaveRiskReviewSuggestion(ctx, RiskReviewSuggestionInput{
		MatchID: f.matchID, FactsDigest: digest, Source: RiskReviewSourceRule,
		RuleID: "linked_finding_resolved", RulesetVersion: RiskReviewRulesetVersion,
		Verdict: "already_covered", Confidence: "high", RecommendedAction: "close",
		ReasonCode: "linked_finding_resolved",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyRiskReviewRuleAutoClose(ctx, f.matchID, saved.ID, "exact_version_cpe", digest); !errors.Is(err, ErrRiskReviewInvalidInput) {
		t.Fatalf("non-whitelisted auto-close err=%v", err)
	}
	closed, err := store.ApplyRiskReviewRuleAutoClose(ctx, f.matchID, saved.ID, "linked_finding_resolved", digest)
	if err != nil || !closed {
		t.Fatalf("auto close=%v err=%v", closed, err)
	}
	detail, _ := store.GetMatch(ctx, f.matchID)
	if detail.Match.TriageState != "closed" {
		t.Fatalf("state=%s", detail.Match.TriageState)
	}
	var source, ruleID string
	if err := d.QueryRow(`SELECT triage_source, triage_rule_id FROM risk_intel_matches WHERE id=$1`, f.matchID).Scan(&source, &ruleID); err != nil {
		t.Fatal(err)
	}
	if source != "rule" || ruleID != "linked_finding_resolved" {
		t.Fatalf("provenance source=%q rule=%q", source, ruleID)
	}
	// Still applies: refresh digest only, never reopen.
	reopened, err := store.ReopenRiskReviewRuleAutoClose(ctx, f.matchID, true, "newdigest")
	if err != nil || reopened {
		t.Fatalf("reopen(still)=%v err=%v", reopened, err)
	}
	// No longer applies: reopen and clear provenance.
	reopened, err = store.ReopenRiskReviewRuleAutoClose(ctx, f.matchID, false, "")
	if err != nil || !reopened {
		t.Fatalf("reopen=false err=%v", err)
	}
	detail, _ = store.GetMatch(ctx, f.matchID)
	if detail.Match.TriageState != "pending_review" {
		t.Fatalf("after reopen state=%s", detail.Match.TriageState)
	}
	if err := d.QueryRow(`SELECT triage_source, triage_rule_id FROM risk_intel_matches WHERE id=$1`, f.matchID).Scan(&source, &ruleID); err != nil {
		t.Fatal(err)
	}
	if source != "" || ruleID != "" {
		t.Fatalf("provenance not cleared: %q %q", source, ruleID)
	}
	// Human transition marks the row human and prevents auto-close.
	if _, err := store.TransitionTriage(ctx, f.matchID, detail.Match.Revision, "in_review", "look", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT triage_source FROM risk_intel_matches WHERE id=$1`, f.matchID).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "human" {
		t.Fatalf("manual transition source=%q", source)
	}
}

func TestRiskReviewRunLifecycleBudgetAndIdempotency(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_runs"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	key := "idem-run-test"
	run, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{5, 3, 5}, Language: "zh-CN", IdempotencyKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.MatchIDs) != 2 || run.MatchIDs[0] != 3 || run.MatchIDs[1] != 5 || run.Status != "queued" {
		t.Fatalf("run=%+v", run)
	}
	dup, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{3}, IdempotencyKey: key,
	})
	if err != nil || dup.ID != run.ID {
		t.Fatalf("idempotent create dup=%+v err=%v", dup, err)
	}
	claimed, err := store.ClaimNextRiskReviewRun(ctx, 0)
	if err != nil || claimed == nil || claimed.ID != run.ID || claimed.Status != "running" {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if err := store.RenewRiskReviewRunLease(ctx, run.ID, 0); err != nil {
		t.Fatal(err)
	}
	cancelled, err := store.CancelRiskReviewRun(ctx, run.ID, nil)
	if err != nil || cancelled.Status != "running" || cancelled.CancelRequestedAt == "" {
		t.Fatalf("cancel=%+v err=%v", cancelled, err)
	}
	if err := store.FinishRiskReviewRun(ctx, run.ID, "cancelled", RiskReviewRunCounts{Total: 2, Skipped: 1}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CancelRiskReviewRun(ctx, run.ID, nil); !errors.Is(err, ErrRiskReviewRunState) {
		t.Fatalf("cancel terminal err=%v", err)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_review_runs WHERE status='running'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("running runs=%d err=%v", n, err)
	}
	retryRun, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{9, 7, 8},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimNextRiskReviewRun(ctx, 0); err != nil {
		t.Fatal(err)
	}
	counts := RiskReviewRunCounts{
		Total: 3, Suggested: 1, Rejected: 1, Failed: 1,
		ItemOutcomes: map[string]string{"7": "failed", "8": "rejected", "9": "suggested"},
	}
	if err := store.FinishRiskReviewRun(ctx, retryRun.ID, "completed", counts, "partial_failures", ""); err != nil {
		t.Fatal(err)
	}
	retryIDs, err := store.RiskReviewRetryMatchIDs(ctx, retryRun.ID)
	if err != nil || len(retryIDs) != 2 || retryIDs[0] != 7 || retryIDs[1] != 8 {
		t.Fatalf("retry ids=%v err=%v", retryIDs, err)
	}
	// Budget: conditional UPSERT never exceeds the limit.
	ok1, err := store.ClaimRiskReviewDailyBudget(ctx, 2)
	if err != nil || !ok1 {
		t.Fatalf("budget 1: %v %v", ok1, err)
	}
	ok2, err := store.ClaimRiskReviewDailyBudget(ctx, 2)
	if err != nil || !ok2 {
		t.Fatalf("budget 2: %v %v", ok2, err)
	}
	ok3, err := store.ClaimRiskReviewDailyBudget(ctx, 2)
	if err != nil || ok3 {
		t.Fatalf("budget 3 must be denied: %v %v", ok3, err)
	}
	used, err := store.RiskReviewDailyCallsUsed(ctx)
	if err != nil || used != 2 {
		t.Fatalf("daily calls used=%d err=%v, want 2", used, err)
	}
}

func TestRiskReviewAutoRunGateStopsRetryLoop(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_auto_gate"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	run, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "auto", Mode: "pending", Language: "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().UTC().Add(-time.Minute)
	reason, err := store.RiskReviewAutoRunGate(ctx, since)
	if err != nil || reason != "active" {
		t.Fatalf("active gate=%q err=%v", reason, err)
	}
	if _, err := store.ClaimNextRiskReviewRun(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRiskReviewRun(ctx, run.ID, "failed", RiskReviewRunCounts{}, "budget_exhausted", "daily budget exhausted"); err != nil {
		t.Fatal(err)
	}
	reason, err = store.RiskReviewAutoRunGate(ctx, since)
	if err != nil || reason != "cooldown" {
		t.Fatalf("cooldown gate=%q err=%v", reason, err)
	}
	if _, err := d.ExecContext(ctx, `
UPDATE risk_review_runs SET created_at = now() - interval '2 hours' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	reason, err = store.RiskReviewAutoRunGate(ctx, since)
	if err != nil || reason != "recent_failure" {
		t.Fatalf("recent failure gate=%q err=%v", reason, err)
	}
	if _, err := d.ExecContext(ctx, `
UPDATE risk_review_runs SET finished_at = now() - interval '2 hours' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	reason, err = store.RiskReviewAutoRunGate(ctx, since)
	if err != nil || reason != "" {
		t.Fatalf("released gate=%q err=%v", reason, err)
	}
}

func TestRiskReviewExpiredLeaseResumesWithinAttemptLimit(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_resume"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	run, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{11, 12, 13},
	})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= RiskReviewMaxRunAttempts; attempt++ {
		claimed, err := store.ClaimNextRiskReviewRun(ctx, 0)
		if err != nil || claimed == nil || claimed.ID != run.ID {
			t.Fatalf("attempt %d claim=%+v err=%v", attempt, claimed, err)
		}
		if claimed.AttemptCount != attempt {
			t.Fatalf("attempt %d count=%d", attempt, claimed.AttemptCount)
		}
		if _, err := d.Exec(`UPDATE risk_review_runs SET lease_expires_at = now() - interval '1 minute' WHERE id=$1`, run.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RecoverExpiredRiskReviewRuns(ctx); err != nil {
			t.Fatal(err)
		}
		after, err := store.GetRiskReviewRun(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if attempt < RiskReviewMaxRunAttempts {
			if after.Status != "queued" || after.ErrorCode != "" {
				t.Fatalf("attempt %d recovery status=%s code=%s", attempt, after.Status, after.ErrorCode)
			}
		} else if after.Status != "failed" || after.ErrorCode != "run_lease_expired" {
			t.Fatalf("final attempt status=%s code=%s", after.Status, after.ErrorCode)
		}
	}

	cancelRun, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{21},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimNextRiskReviewRun(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CancelRiskReviewRun(ctx, cancelRun.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE risk_review_runs SET lease_expires_at = now() - interval '1 minute' WHERE id=$1`, cancelRun.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecoverExpiredRiskReviewRuns(ctx); err != nil {
		t.Fatal(err)
	}
	cancelled, err := store.GetRiskReviewRun(ctx, cancelRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != "cancelled" || cancelled.CancelledAt == "" {
		t.Fatalf("cancel recovery status=%s cancelled_at=%q", cancelled.Status, cancelled.CancelledAt)
	}
}

func TestRiskReviewInterruptedRunIsReleasedForResume(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_interrupt"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	run, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{31, 32},
	})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= RiskReviewMaxRunAttempts; attempt++ {
		claimed, err := store.ClaimNextRiskReviewRun(ctx, 0)
		if err != nil || claimed == nil || claimed.ID != run.ID {
			t.Fatalf("attempt %d claim=%+v err=%v", attempt, claimed, err)
		}
		counts := RiskReviewRunCounts{
			Total: 2, Suggested: 1, ItemOutcomes: map[string]string{"31": "suggested"},
			RejectCounts: map[string]int{}, TokenUsage: map[string]any{"input_tokens": 12},
		}
		status, err := store.ReleaseRiskReviewRunOnInterrupt(ctx, run.ID, counts, "worker shutting down")
		if err != nil {
			t.Fatal(err)
		}
		if attempt < RiskReviewMaxRunAttempts {
			if status != "queued" {
				t.Fatalf("attempt %d release status=%q", attempt, status)
			}
			after, err := store.GetRiskReviewRun(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Status != "queued" || after.ErrorCode != "" || after.AttemptCount != attempt {
				t.Fatalf("attempt %d after release status=%s code=%s attempts=%d",
					attempt, after.Status, after.ErrorCode, after.AttemptCount)
			}
			if after.Suggested != 1 || after.ItemOutcomes["31"] != "suggested" {
				t.Fatalf("attempt %d progress not preserved: %+v", attempt, after)
			}
			if after.LeaseExpiresAt != "" {
				t.Fatalf("attempt %d lease not cleared: %q", attempt, after.LeaseExpiresAt)
			}
			continue
		}
		if status != "failed" {
			t.Fatalf("final release status=%q", status)
		}
		after, err := store.GetRiskReviewRun(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Status != "failed" || after.ErrorCode != "run_interrupted" {
			t.Fatalf("final after release status=%s code=%s", after.Status, after.ErrorCode)
		}
	}

	cancelRun, err := store.CreateRiskReviewRun(ctx, RiskReviewRunInput{
		Trigger: "manual", Mode: "ids", MatchIDs: []int64{41},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimNextRiskReviewRun(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CancelRiskReviewRun(ctx, cancelRun.ID, nil); err != nil {
		t.Fatal(err)
	}
	status, err := store.ReleaseRiskReviewRunOnInterrupt(ctx, cancelRun.ID, RiskReviewRunCounts{}, "worker shutting down")
	if err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("cancel wins: release status=%q", status)
	}
	cancelled, err := store.GetRiskReviewRun(ctx, cancelRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != "cancelled" || cancelled.CancelledAt == "" {
		t.Fatalf("cancelled run status=%s cancelled_at=%q", cancelled.Status, cancelled.CancelledAt)
	}
	status, err = store.ReleaseRiskReviewRunOnInterrupt(ctx, cancelRun.ID, RiskReviewRunCounts{}, "duplicate release")
	if err != nil || status != "" {
		t.Fatalf("release of terminal run status=%q err=%v", status, err)
	}
}

func TestRiskVerificationStateMachineAndEvidence(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_verification"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "verify")
	store := d.RiskCalendar()
	ctx := context.Background()
	task, err := d.CreateTaskWithOptions("risk verify task", "verify", TaskCreateOptions{TaskMode: TaskModeRiskVerify})
	if err != nil {
		t.Fatal(err)
	}
	req, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{
		MatchID: f.matchID, Mode: "detect_only", Checks: []string{"http_fingerprint"}, IdempotencyKey: "verify-idem",
	})
	if err != nil {
		t.Fatal(err)
	}
	dup, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{
		MatchID: f.matchID, Mode: "detect_only", Checks: []string{"http_fingerprint"}, IdempotencyKey: "verify-idem",
	})
	if err != nil || dup.ID != req.ID {
		t.Fatalf("idempotent verification dup=%+v err=%v", dup, err)
	}
	if _, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{
		MatchID: f.matchID, Mode: "detect_only", Checks: []string{"http_fingerprint"},
	}); err != nil {
		t.Fatalf("second request with active one should return existing: %v", err)
	}
	if err := store.AttachTaskToRiskVerificationRequest(ctx, req.ID, task.ID); err != nil {
		t.Fatal(err)
	}
	evidence := map[string]any{
		"checks":  []map[string]any{{"check": "http_fingerprint", "outcome": "matched_present", "details": map[string]any{"status": 200}}},
		"summary": "http_fingerprint=matched_present",
	}
	obs1, err := store.UpsertRiskVerificationObservation(ctx, req.ID, evidence)
	if err != nil || obs1 <= 0 {
		t.Fatalf("upsert obs: %d %v", obs1, err)
	}
	obs2, err := store.UpsertRiskVerificationObservation(ctx, req.ID, evidence)
	if err != nil || obs2 != obs1 {
		t.Fatalf("upsert must be idempotent on the unique key: %d vs %d err=%v", obs1, obs2, err)
	}
	got, err := store.GetRiskVerificationObservation(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	result, level, err := AggregateRiskVerificationObservation(got.Evidence)
	if err != nil || result != "confirmed" || level != "present" {
		t.Fatalf("aggregate=%q/%q err=%v", result, level, err)
	}
	if _, err := store.CompleteRiskVerificationRequest(ctx, req.ID, result, level, 0, nil, "missing observation"); !errors.Is(err, ErrRiskReviewInvalidInput) {
		t.Fatalf("complete without observation err=%v", err)
	}
	if _, err := store.CompleteRiskVerificationRequest(ctx, req.ID, result, level, got.ID, nil, "summary"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompleteRiskVerificationRequest(ctx, req.ID, result, level, got.ID, nil, "summary"); !errors.Is(err, ErrRiskVerificationState) {
		t.Fatalf("second complete err=%v", err)
	}
	before, _ := store.GetMatch(ctx, f.matchID)
	match1, changed, err := store.ApplyRiskVerificationEvidence(ctx, req.ID)
	if err != nil || !changed {
		t.Fatalf("apply evidence changed=%v err=%v", changed, err)
	}
	if match1.EvidenceLevel != "confirmed_present" || match1.ExploitabilityState != "inconclusive" || match1.TriageState != "pending_review" {
		t.Fatalf("after apply: evidence=%s exploit=%s triage=%s", match1.EvidenceLevel, match1.ExploitabilityState, match1.TriageState)
	}
	if match1.Revision != before.Match.Revision+1 {
		t.Fatalf("revision %d→%d", before.Match.Revision, match1.Revision)
	}
	match2, changed, err := store.ApplyRiskVerificationEvidence(ctx, req.ID)
	if err != nil || changed || match2.Revision != match1.Revision {
		t.Fatalf("second apply changed=%v rev=%d err=%v", changed, match2.Revision, err)
	}
	// Completed request cannot be cancelled and late cancellation callbacks cannot complete.
	if _, err := store.CancelRiskVerificationRequest(ctx, req.ID, nil); !errors.Is(err, ErrRiskVerificationState) {
		t.Fatalf("cancel completed err=%v", err)
	}
	var actorKind, taskRef string
	if err := d.QueryRow(`SELECT actor_kind, COALESCE(task_id::text,'') FROM risk_intel_match_events
		WHERE match_id=$1 AND event_kind='evidence' ORDER BY id DESC LIMIT 1`, f.matchID).Scan(&actorKind, &taskRef); err != nil {
		t.Fatal(err)
	}
	if actorKind != "agent" {
		t.Fatalf("evidence event actor_kind=%q", actorKind)
	}
}

func TestRiskVerificationCancelAndDeadlineSemantics(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_verification_cancel"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "vcancel")
	store := d.RiskCalendar()
	ctx := context.Background()
	req, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{MatchID: f.matchID, Mode: "detect_only"})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := store.CancelRiskVerificationRequest(ctx, req.ID, nil)
	if err != nil || cancelled.Status != "cancelled" || cancelled.ErrorCode != "cancelled_by_user" {
		t.Fatalf("cancel=%+v err=%v", cancelled, err)
	}
	if _, err := store.CompleteRiskVerificationRequest(ctx, req.ID, "inconclusive", "", 1, nil, ""); !errors.Is(err, ErrRiskVerificationState) {
		t.Fatalf("late complete after cancel err=%v", err)
	}
	// A started request past its deadline is expired by the reaper.
	req2, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{MatchID: f.matchID, Mode: "detect_only"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimRiskVerificationRequests(ctx, 10); err != nil {
		t.Fatalf("claim request: %v", err)
	}
	if _, err := d.Exec(`UPDATE risk_verification_requests SET deadline_at = now() - interval '1 minute' WHERE id=$1`, req2.ID); err != nil {
		t.Fatal(err)
	}
	expired, err := store.ExpireRiskVerificationRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range expired {
		if item.RequestID == req2.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expired list missing request %d: %+v", req2.ID, expired)
	}
	after, _ := store.GetRiskVerificationRequest(ctx, req2.ID)
	if after.Status != "failed" || after.ErrorCode != "deadline_exceeded" {
		t.Fatalf("expired request=%+v", after)
	}

	// Queue wait does not consume the execution budget: a request that sat in
	// the queue past its original deadline is still claimable and receives a
	// fresh window when the dispatcher picks it up.
	req3, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{MatchID: f.matchID, Mode: "detect_only"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE risk_verification_requests SET created_at = now() - interval '31 minutes', deadline_at = now() - interval '1 minute' WHERE id=$1`, req3.ID); err != nil {
		t.Fatal(err)
	}
	if expired, err := store.ExpireRiskVerificationRequests(ctx); err != nil {
		t.Fatal(err)
	} else {
		for _, item := range expired {
			if item.RequestID == req3.ID {
				t.Fatalf("queued request %d expired before it was ever claimed", req3.ID)
			}
		}
	}
	claimed, err := store.ClaimRiskVerificationRequests(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var resumed *RiskVerificationRequest
	for _, item := range claimed {
		if item.ID == req3.ID {
			resumed = item
		}
	}
	if resumed == nil {
		t.Fatalf("queued request %d past its original deadline was not claimable", req3.ID)
	}
	deadline, err := time.Parse(time.RFC3339, resumed.DeadlineAt)
	if err != nil {
		t.Fatalf("claimed deadline %q: %v", resumed.DeadlineAt, err)
	}
	if time.Until(deadline) < 20*time.Minute {
		t.Fatalf("claimed request deadline %s did not get a fresh window", resumed.DeadlineAt)
	}
}

func TestAggregateRiskVerificationObservationTable(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantResult string
		wantLevel  string
		wantErr    bool
	}{
		{"present", `{"checks":[{"check":"a","outcome":"no_match"},{"check":"b","outcome":"matched_present"}]}`, "confirmed", "present", false},
		{"exploited_wins", `{"checks":[{"outcome":"matched_present"},{"outcome":"matched_exploited"}]}`, "confirmed", "exploited", false},
		{"not_reproduced", `{"checks":[{"outcome":"no_match"},{"outcome":"no_match"}]}`, "not_reproduced", "", false},
		{"inconclusive_unreachable", `{"checks":[{"outcome":"no_match"},{"outcome":"unreachable"}]}`, "inconclusive", "", false},
		{"inconclusive_blocked", `{"checks":[{"outcome":"blocked"}]}`, "inconclusive", "", false},
		{"inconclusive_error", `{"checks":[{"outcome":"error"}]}`, "inconclusive", "", false},
		{"inconclusive_partial", `{"checks":[{"outcome":"no_match"},{"check":"not_run"}]}`, "inconclusive", "", false},
		{"empty_checks", `{"checks":[]}`, "", "", true},
		{"invalid_json", `not json`, "", "", true},
	}
	for _, tc := range cases {
		result, level, err := AggregateRiskVerificationObservation([]byte(tc.raw))
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
		if result != tc.wantResult || level != tc.wantLevel {
			t.Fatalf("%s: got %q/%q want %q/%q", tc.name, result, level, tc.wantResult, tc.wantLevel)
		}
	}
}
