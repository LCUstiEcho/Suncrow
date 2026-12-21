package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestRiskReviewAutoVerifyCandidatesMetricsAndRetention(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_review_p3"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "p3")
	store := d.RiskCalendar()
	ctx := context.Background()

	digest := factsDigestOf(t, store, f.matchID)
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
	candidates, err := store.ListRiskAutoVerificationCandidates(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("candidate must require an authorization window: %+v", candidates)
	}
	summary, err := store.RiskReviewSummary(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.VerificationGate.Candidates != 1 || summary.VerificationGate.ScopeReady != 0 ||
		summary.VerificationGate.Blocked["company_authorization_missing"] != 1 {
		t.Fatalf("gate before authorization=%+v", summary.VerificationGate)
	}
	now := time.Now().UTC()
	if _, err := d.Authorizations().Create(ctx, f.companyID, CompanyAuthorizationCreate{
		AuthorizedBy: "p3-test", AuthorizationRef: fmt.Sprintf("p3-%d", now.UnixNano()),
		StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
	}, "p3-test"); err != nil {
		t.Fatal(err)
	}
	// An empty authorization snapshot inherits the approved company_scope, so
	// without any approved scope there is still no auto-verification target.
	candidates, err = store.ListRiskAutoVerificationCandidates(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("candidate must require an approved company scope: %+v", candidates)
	}
	summary, err = store.RiskReviewSummary(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.VerificationGate.Candidates != 1 || summary.VerificationGate.ScopeReady != 0 ||
		summary.VerificationGate.Blocked["approved_scope_missing"] != 1 {
		t.Fatalf("gate before approved scope=%+v", summary.VerificationGate)
	}
	if _, err := d.Exec(`INSERT INTO company_scope(company_id, kind, domain, raw, reason, approved_by_operator)
		VALUES ($1, 'domain', 'risk-triage.example', 'risk-triage.example', 'p3-test', TRUE)`, f.companyID); err != nil {
		t.Fatal(err)
	}
	scopes, err := d.ProxyNodes().ProbeScope(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if !ProxyScopeAllowsTarget(scopes, "sub.risk-triage.example") {
		t.Fatalf("effective scope=%+v must allow the company subdomain", scopes)
	}
	if ProxyScopeAllowsTarget(scopes, "outside.example") {
		t.Fatalf("effective scope=%+v must reject an unrelated host", scopes)
	}
	candidates, err = store.ListRiskAutoVerificationCandidates(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].MatchID != f.matchID || candidates[0].SuggestionID != saved.ID {
		t.Fatalf("candidates=%+v", candidates)
	}
	summary, err = store.RiskReviewSummary(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.VerificationGate.Candidates != 1 || summary.VerificationGate.ScopeReady != 1 ||
		len(summary.VerificationGate.Blocked) != 0 {
		t.Fatalf("gate ready=%+v", summary.VerificationGate)
	}

	summary, err = store.RiskReviewSummary(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Metrics.ActiveRuleSuggestions != 1 {
		t.Fatalf("active rule metric=%+v", summary.Metrics)
	}

	req, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{
		MatchID: f.matchID, SuggestionID: &saved.ID, Mode: "detect_only",
		Checks: []string{"http_fingerprint", "version_probe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	candidates, err = store.ListRiskAutoVerificationCandidates(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("same suggestion must not be auto-verified twice: %+v", candidates)
	}
	summary, err = store.RiskReviewSummary(ctx, f.companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Metrics.VerificationsQueued < 1 {
		t.Fatalf("verification metrics=%+v", summary.Metrics)
	}

	// Age all four retained record families past their windows.
	if _, err := d.Exec(`UPDATE risk_review_suggestions
		SET status='superseded', created_at = now() - interval '100 days' WHERE id=$1`, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE risk_verification_requests
		SET status='completed', result='inconclusive', finished_at=now(),
		    created_at = now() - interval '200 days' WHERE id=$1`, req.ID); err != nil {
		t.Fatal(err)
	}
	var oldRunID int64
	if err := d.QueryRow(`INSERT INTO risk_review_runs
		(company_id, trigger, mode, status, created_at, finished_at)
		VALUES ($1, 'manual', 'pending', 'completed', now() - interval '200 days', now() - interval '200 days')
		RETURNING id`, f.companyID).Scan(&oldRunID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO risk_review_daily_usage(day, company_id, calls_used)
		VALUES ((now() AT TIME ZONE 'UTC')::date - 500, 987654, 3)`); err != nil {
		t.Fatal(err)
	}
	result, err := store.CleanupRiskReviewRetention(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if result.SupersededSuggestions < 1 || result.Runs < 1 || result.Verifications < 1 || result.DailyUsage < 1 {
		t.Fatalf("retention result=%+v", result)
	}
	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_review_suggestions WHERE id=$1`, saved.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("superseded suggestion still present: count=%d err=%v", count, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_verification_requests WHERE id=$1`, req.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old verification still present: count=%d err=%v", count, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_review_runs WHERE id=$1`, oldRunID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old run still present: count=%d err=%v", count, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_review_daily_usage WHERE company_id=987654`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old daily usage still present: count=%d err=%v", count, err)
	}
}
