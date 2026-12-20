package db

import "context"

// RiskReviewMetrics are the continuously observed automation KPIs for the
// review queue. They are aggregate counters, never per-match payloads.
type RiskReviewMetrics struct {
	Accepted               int   `json:"accepted"`
	Dismissed              int   `json:"dismissed"`
	ActiveRuleSuggestions  int   `json:"active_rule_suggestions"`
	ActiveAISuggestions    int   `json:"active_ai_suggestions"`
	VerificationsQueued    int   `json:"verifications_queued"`
	VerificationsRunning   int   `json:"verifications_running"`
	VerificationsCompleted int   `json:"verifications_completed"`
	VerificationsFailed    int   `json:"verifications_failed"`
	VerificationsCancelled int   `json:"verifications_cancelled"`
	AutoVerifications      int   `json:"auto_verifications"`
	Confirmed              int   `json:"confirmed"`
	NotReproduced          int   `json:"not_reproduced"`
	Inconclusive           int   `json:"inconclusive"`
	TokensUsed             int64 `json:"tokens_used"`
}

func (s *RiskCalendarStore) riskReviewMetrics(ctx context.Context, companyID int64) (RiskReviewMetrics, error) {
	var out RiskReviewMetrics
	companyCond := ""
	args := []any{}
	if companyID > 0 {
		companyCond = " AND sc.kind = 'company' AND sc.company_id = $1"
		args = append(args, companyID)
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT
    COUNT(*) FILTER (WHERE s.status = 'accepted'),
    COUNT(*) FILTER (WHERE s.status = 'dismissed'),
    COUNT(*) FILTER (WHERE s.status = 'active' AND s.source = 'rule'),
    COUNT(*) FILTER (WHERE s.status = 'active' AND s.source = 'ai')
FROM risk_review_suggestions s
JOIN risk_intel_matches m ON m.id = s.match_id
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.active`+companyCond, args...).Scan(
		&out.Accepted, &out.Dismissed, &out.ActiveRuleSuggestions, &out.ActiveAISuggestions); err != nil {
		return out, err
	}

	verifyCond := ""
	verifyArgs := []any{}
	if companyID > 0 {
		verifyCond = " AND v.company_id = $1"
		verifyArgs = append(verifyArgs, companyID)
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT
    COUNT(*) FILTER (WHERE v.status = 'queued'),
    COUNT(*) FILTER (WHERE v.status = 'running'),
    COUNT(*) FILTER (WHERE v.status = 'completed'),
    COUNT(*) FILTER (WHERE v.status = 'failed'),
    COUNT(*) FILTER (WHERE v.status = 'cancelled'),
    COUNT(*) FILTER (WHERE v.requested_by IS NULL),
    COUNT(*) FILTER (WHERE v.status = 'completed' AND v.result = 'confirmed'),
    COUNT(*) FILTER (WHERE v.status = 'completed' AND v.result = 'not_reproduced'),
    COUNT(*) FILTER (WHERE v.status = 'completed' AND v.result = 'inconclusive')
FROM risk_verification_requests v
WHERE TRUE`+verifyCond, verifyArgs...).Scan(
		&out.VerificationsQueued, &out.VerificationsRunning, &out.VerificationsCompleted,
		&out.VerificationsFailed, &out.VerificationsCancelled, &out.AutoVerifications,
		&out.Confirmed, &out.NotReproduced, &out.Inconclusive); err != nil {
		return out, err
	}

	runCond := ""
	runArgs := []any{}
	if companyID > 0 {
		runCond = " AND company_id = $1"
		runArgs = append(runArgs, companyID)
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(
    COALESCE(NULLIF(token_usage ->> 'input_tokens', '')::bigint, 0) +
    COALESCE(NULLIF(token_usage ->> 'output_tokens', '')::bigint, 0) +
    COALESCE(NULLIF(token_usage ->> 'cache_read_tokens', '')::bigint, 0) +
    COALESCE(NULLIF(token_usage ->> 'cache_write_tokens', '')::bigint, 0)
), 0)
FROM risk_review_runs
WHERE status = 'completed'`+runCond, runArgs...).Scan(&out.TokensUsed); err != nil {
		return out, err
	}
	return out, nil
}
