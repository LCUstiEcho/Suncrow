package db

import (
	"context"
	"time"
)

const (
	riskReviewSupersededRetentionDays = 90
	riskReviewRunRetentionDays        = 180
	riskVerificationRetentionDays     = 180
	riskReviewUsageRetentionDays      = 400
)

// RiskReviewRetentionResult reports how many historical rows were removed in
// one retention pass.
type RiskReviewRetentionResult struct {
	SupersededSuggestions int64
	Runs                  int64
	Verifications         int64
	DailyUsage            int64
}

// CleanupRiskReviewRetention removes terminal audit rows after their retention
// window. Accepted/dismissed suggestions stay attached to their match, and
// verification evidence remains in asset_observations/finding_retests.
func (s *RiskCalendarStore) CleanupRiskReviewRetention(ctx context.Context, now time.Time) (RiskReviewRetentionResult, error) {
	var out RiskReviewRetentionResult
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
DELETE FROM risk_review_suggestions
WHERE status = 'superseded' AND created_at < $1::timestamptz - make_interval(days => $2)`,
		now.UTC(), riskReviewSupersededRetentionDays)
	if err != nil {
		return out, err
	}
	out.SupersededSuggestions, _ = res.RowsAffected()

	res, err = tx.ExecContext(ctx, `
DELETE FROM risk_review_runs
WHERE status IN ('completed', 'failed', 'cancelled')
  AND created_at < $1::timestamptz - make_interval(days => $2)`,
		now.UTC(), riskReviewRunRetentionDays)
	if err != nil {
		return out, err
	}
	out.Runs, _ = res.RowsAffected()

	res, err = tx.ExecContext(ctx, `
DELETE FROM risk_verification_requests
WHERE status IN ('completed', 'failed', 'cancelled')
  AND created_at < $1::timestamptz - make_interval(days => $2)`,
		now.UTC(), riskVerificationRetentionDays)
	if err != nil {
		return out, err
	}
	out.Verifications, _ = res.RowsAffected()

	res, err = tx.ExecContext(ctx, `
DELETE FROM risk_review_daily_usage
WHERE day < ($1::timestamptz AT TIME ZONE 'UTC')::date - $2::int`,
		now.UTC(), riskReviewUsageRetentionDays)
	if err != nil {
		return out, err
	}
	out.DailyUsage, _ = res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return RiskReviewRetentionResult{}, err
	}
	return out, nil
}
