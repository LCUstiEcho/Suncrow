package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type RiskReviewRun struct {
	ID                int64             `json:"id"`
	CompanyID         int64             `json:"company_id,omitempty"`
	Trigger           string            `json:"trigger"`
	Mode              string            `json:"mode"`
	Status            string            `json:"status"`
	AttemptCount      int               `json:"attempt_count,omitempty"`
	RequestedBy       *int64            `json:"requested_by,omitempty"`
	MatchIDs          []int64           `json:"match_ids,omitempty"`
	Language          string            `json:"language,omitempty"`
	RulesetVersion    string            `json:"ruleset_version,omitempty"`
	PromptVersion     string            `json:"prompt_version,omitempty"`
	ModelProfileID    *int64            `json:"model_profile_id,omitempty"`
	RetryOf           *int64            `json:"retry_of,omitempty"`
	LimitCount        int               `json:"limit,omitempty"`
	Total             int               `json:"total"`
	Suggested         int               `json:"suggested"`
	Skipped           int               `json:"skipped"`
	Rejected          int               `json:"rejected"`
	RejectCounts      map[string]int    `json:"reject_counts,omitempty"`
	Failed            int               `json:"failed"`
	ItemOutcomes      map[string]string `json:"-"`
	TokenUsage        map[string]any    `json:"token_usage,omitempty"`
	ErrorCode         string            `json:"error_code,omitempty"`
	Error             string            `json:"error,omitempty"`
	LeaseExpiresAt    string            `json:"lease_expires_at,omitempty"`
	CancelRequestedAt string            `json:"cancel_requested_at,omitempty"`
	CancelledAt       string            `json:"cancelled_at,omitempty"`
	CancelledBy       *int64            `json:"cancelled_by,omitempty"`
	CreatedAt         string            `json:"created_at"`
	StartedAt         string            `json:"started_at,omitempty"`
	FinishedAt        string            `json:"finished_at,omitempty"`
}

type RiskReviewRunInput struct {
	CompanyID      int64
	Trigger        string
	Mode           string
	RequestedBy    *int64
	MatchIDs       []int64
	Language       string
	RulesetVersion string
	PromptVersion  string
	ModelProfileID *int64
	RetryOf        *int64
	IdempotencyKey string
	Limit          int
}

type RiskReviewRunCounts struct {
	Total        int
	Suggested    int
	Skipped      int
	Rejected     int
	Failed       int
	ItemOutcomes map[string]string
	RejectCounts map[string]int
	TokenUsage   map[string]any
}

const riskReviewRunSelect = `
SELECT id, COALESCE(company_id, 0), trigger, mode, status, COALESCE(requested_by, 0),
       COALESCE(array_to_json(match_ids)::text, '[]'), language, ruleset_version, prompt_version,
       COALESCE(model_profile_id, 0), COALESCE(retry_of, 0), limit_count, attempt_count,
       total, suggested, skipped, rejected, reject_counts::text, failed, item_outcomes::text, token_usage::text,
       error_code, error,
       COALESCE(to_char(lease_expires_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(cancel_requested_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(cancelled_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(cancelled_by, 0),
       to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       COALESCE(to_char(started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(finished_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')
FROM risk_review_runs`

func scanRiskReviewRun(scanner interface{ Scan(dest ...any) error }) (*RiskReviewRun, error) {
	var out RiskReviewRun
	var matchIDs, rejectCounts, itemOutcomes, tokenUsage string
	var requestedBy, modelProfileID, retryOf, cancelledBy int64
	if err := scanner.Scan(&out.ID, &out.CompanyID, &out.Trigger, &out.Mode, &out.Status, &requestedBy,
		&matchIDs, &out.Language, &out.RulesetVersion, &out.PromptVersion,
		&modelProfileID, &retryOf, &out.LimitCount, &out.AttemptCount,
		&out.Total, &out.Suggested, &out.Skipped, &out.Rejected, &rejectCounts, &out.Failed, &itemOutcomes, &tokenUsage,
		&out.ErrorCode, &out.Error, &out.LeaseExpiresAt, &out.CancelRequestedAt, &out.CancelledAt,
		&cancelledBy, &out.CreatedAt, &out.StartedAt, &out.FinishedAt); err != nil {
		return nil, err
	}
	if requestedBy > 0 {
		v := requestedBy
		out.RequestedBy = &v
	}
	if modelProfileID > 0 {
		v := modelProfileID
		out.ModelProfileID = &v
	}
	if retryOf > 0 {
		v := retryOf
		out.RetryOf = &v
	}
	if cancelledBy > 0 {
		v := cancelledBy
		out.CancelledBy = &v
	}
	_ = json.Unmarshal([]byte(matchIDs), &out.MatchIDs)
	if out.MatchIDs == nil {
		out.MatchIDs = []int64{}
	}
	out.RejectCounts = map[string]int{}
	_ = json.Unmarshal([]byte(rejectCounts), &out.RejectCounts)
	out.ItemOutcomes = map[string]string{}
	_ = json.Unmarshal([]byte(itemOutcomes), &out.ItemOutcomes)
	out.TokenUsage = map[string]any{}
	_ = json.Unmarshal([]byte(tokenUsage), &out.TokenUsage)
	return &out, nil
}

func normalizeRiskReviewRunIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// CreateRiskReviewRun inserts a queued run. Idempotency keys and the
// one-active-run-per-key unique index make duplicate submissions safe.
func (s *RiskCalendarStore) CreateRiskReviewRun(ctx context.Context, in RiskReviewRunInput) (*RiskReviewRun, error) {
	in.Trigger = strings.TrimSpace(in.Trigger)
	in.Mode = strings.TrimSpace(in.Mode)
	in.Language = strings.TrimSpace(in.Language)
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.Trigger == "" {
		in.Trigger = "manual"
	}
	switch in.Trigger {
	case "auto", "manual", "retry":
	default:
		return nil, ErrRiskReviewInvalidInput
	}
	if in.Mode != "pending" && in.Mode != "ids" {
		return nil, ErrRiskReviewInvalidInput
	}
	ids := normalizeRiskReviewRunIDs(in.MatchIDs)
	if in.Mode == "ids" {
		if len(ids) == 0 || len(ids) > RiskReviewMaxIDsPerRun {
			return nil, ErrRiskReviewInvalidInput
		}
	} else {
		ids = []int64{}
	}
	if in.Limit <= 0 || in.Limit > RiskReviewMaxIDsPerRun {
		in.Limit = RiskReviewMaxIDsPerRun
	}
	if in.RulesetVersion == "" {
		in.RulesetVersion = RiskReviewRulesetVersion
	}
	if in.PromptVersion == "" {
		in.PromptVersion = RiskReviewPromptVersion
	}
	if in.IdempotencyKey != "" {
		existing, err := s.findRiskReviewRunByIdempotency(ctx, in.RequestedBy, in.IdempotencyKey)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			return existing, nil
		}
	}
	rawIDs, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	var company any
	if in.CompanyID > 0 {
		company = in.CompanyID
	}
	total := len(ids)
	var id int64
	err = s.db.QueryRowContext(ctx, `
INSERT INTO risk_review_runs
    (company_id, trigger, mode, status, requested_by, match_ids, language, ruleset_version,
     prompt_version, model_profile_id, retry_of, idempotency_key, limit_count, total)
VALUES ($1,$2,$3,'queued',$4,ARRAY(SELECT jsonb_array_elements_text($5::jsonb)::bigint),$6,$7,$8,$9,$10,$11,$12,$13)
RETURNING id`,
		company, in.Trigger, in.Mode, in.RequestedBy, string(rawIDs), in.Language, in.RulesetVersion,
		in.PromptVersion, in.ModelProfileID, in.RetryOf, in.IdempotencyKey, in.Limit, total).Scan(&id)
	if err != nil {
		if in.IdempotencyKey != "" {
			if existing, findErr := s.findRiskReviewRunByIdempotency(ctx, in.RequestedBy, in.IdempotencyKey); findErr == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return s.GetRiskReviewRun(ctx, id)
}

func (s *RiskCalendarStore) findRiskReviewRunByIdempotency(ctx context.Context, requestedBy *int64, key string) (*RiskReviewRun, error) {
	var actor int64
	if requestedBy != nil {
		actor = *requestedBy
	}
	row := s.db.QueryRowContext(ctx, riskReviewRunSelect+`
WHERE idempotency_key = $1 AND COALESCE(requested_by, 0) = $2
ORDER BY id DESC LIMIT 1`, key, actor)
	run, err := scanRiskReviewRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return run, err
}

func (s *RiskCalendarStore) GetRiskReviewRun(ctx context.Context, id int64) (*RiskReviewRun, error) {
	run, err := scanRiskReviewRun(s.db.QueryRowContext(ctx, riskReviewRunSelect+` WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskReviewRunNotFound
	}
	return run, err
}

func (s *RiskCalendarStore) ListRiskReviewRuns(ctx context.Context, companyID int64, limit int) ([]RiskReviewRun, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	query := riskReviewRunSelect
	args := []any{}
	if companyID > 0 {
		query += ` WHERE (company_id = $1 OR company_id IS NULL)`
		args = append(args, companyID)
	}
	query += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskReviewRun{}
	for rows.Next() {
		run, err := scanRiskReviewRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *run)
	}
	return out, rows.Err()
}

const RiskReviewMaxRunAttempts = 3

// ClaimNextRiskReviewRun atomically moves the oldest queued run to running.
func (s *RiskCalendarStore) ClaimNextRiskReviewRun(ctx context.Context, lease time.Duration) (*RiskReviewRun, error) {
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	seconds := int(lease / time.Second)
	if seconds < 30 {
		seconds = 30
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
UPDATE risk_review_runs
SET status = 'running',
    started_at = COALESCE(started_at, now()),
    attempt_count = attempt_count + 1,
    lease_expires_at = now() + ($1 * interval '1 second')
WHERE id = (
    SELECT id FROM risk_review_runs
    WHERE status = 'queued'
    ORDER BY id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id`, seconds).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetRiskReviewRun(ctx, id)
}

func (s *RiskCalendarStore) RenewRiskReviewRunLease(ctx context.Context, id int64, lease time.Duration) error {
	seconds := int(lease / time.Second)
	if seconds < 30 {
		seconds = 30
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_review_runs
SET lease_expires_at = now() + ($1 * interval '1 second')
WHERE id = $2 AND status = 'running'`, seconds, id)
	return err
}

// RecoverExpiredRiskReviewRuns requeues expired runs while they still have
// attempts left. Cancellation wins over recovery; only the final exhausted
// attempt becomes a terminal failure.
func (s *RiskCalendarStore) RecoverExpiredRiskReviewRuns(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_review_runs
SET status = CASE
        WHEN cancel_requested_at IS NOT NULL THEN 'cancelled'
        WHEN attempt_count >= $1 THEN 'failed'
        ELSE 'queued'
    END,
    error_code = CASE
        WHEN cancel_requested_at IS NULL AND attempt_count >= $1 THEN 'run_lease_expired'
        ELSE ''
    END,
    error = CASE
        WHEN cancel_requested_at IS NULL AND attempt_count >= $1
            THEN 'run lease expired after ' || $1::text || ' attempts'
        ELSE ''
    END,
    cancelled_at = CASE
        WHEN cancel_requested_at IS NOT NULL THEN COALESCE(cancelled_at, now())
        ELSE cancelled_at
    END,
    finished_at = CASE
        WHEN cancel_requested_at IS NOT NULL OR attempt_count >= $1 THEN now()
        ELSE NULL
    END,
    lease_expires_at = NULL
WHERE status = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()`, RiskReviewMaxRunAttempts)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ReleaseRiskReviewRunOnInterrupt persists partial progress for a run whose
// worker is going away (shutdown, cancelled context) and puts the run back in
// the queue while attempts remain. Operator cancellation wins; the final
// allowed attempt becomes a terminal failure instead of looping forever.
// An empty status means the run was no longer running and was left untouched.
func (s *RiskCalendarStore) ReleaseRiskReviewRunOnInterrupt(ctx context.Context, id int64, c RiskReviewRunCounts, reason string) (string, error) {
	rejectRaw := map[string]int{}
	if c.RejectCounts != nil {
		rejectRaw = c.RejectCounts
	}
	tokenRaw := map[string]any{}
	if c.TokenUsage != nil {
		tokenRaw = c.TokenUsage
	}
	rejectJSON, err := json.Marshal(rejectRaw)
	if err != nil {
		return "", err
	}
	tokenJSON, err := json.Marshal(tokenRaw)
	if err != nil {
		return "", err
	}
	itemJSON, err := json.Marshal(riskReviewOutcomeJSON(c.ItemOutcomes))
	if err != nil {
		return "", err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "risk review worker interrupted"
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	var status string
	err = s.db.QueryRowContext(ctx, `
UPDATE risk_review_runs
SET total = $1, suggested = $2, skipped = $3, rejected = $4, reject_counts = $5::jsonb,
    failed = $6, token_usage = $7::jsonb, item_outcomes = $8::jsonb,
    status = CASE
        WHEN cancel_requested_at IS NOT NULL THEN 'cancelled'
        WHEN attempt_count >= $9 THEN 'failed'
        ELSE 'queued'
    END,
    error_code = CASE
        WHEN cancel_requested_at IS NULL AND attempt_count >= $9 THEN 'run_interrupted'
        ELSE ''
    END,
    error = CASE
        WHEN cancel_requested_at IS NULL AND attempt_count >= $9 THEN $10
        ELSE ''
    END,
    cancelled_at = CASE
        WHEN cancel_requested_at IS NOT NULL THEN COALESCE(cancelled_at, now())
        ELSE cancelled_at
    END,
    finished_at = CASE
        WHEN cancel_requested_at IS NOT NULL OR attempt_count >= $9 THEN now()
        ELSE NULL
    END,
    lease_expires_at = NULL
WHERE id = $11 AND status = 'running'
RETURNING status`, c.Total, c.Suggested, c.Skipped, c.Rejected, string(rejectJSON),
		c.Failed, string(tokenJSON), string(itemJSON), RiskReviewMaxRunAttempts, reason, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return status, nil
}

func (s *RiskCalendarStore) UpdateRiskReviewRunProgress(ctx context.Context, id int64, c RiskReviewRunCounts) error {
	rejectRaw := map[string]int{}
	if c.RejectCounts != nil {
		rejectRaw = c.RejectCounts
	}
	tokenRaw := map[string]any{}
	if c.TokenUsage != nil {
		tokenRaw = c.TokenUsage
	}
	rejectJSON, err := json.Marshal(rejectRaw)
	if err != nil {
		return err
	}
	tokenJSON, err := json.Marshal(tokenRaw)
	if err != nil {
		return err
	}
	itemJSON, err := json.Marshal(riskReviewOutcomeJSON(c.ItemOutcomes))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE risk_review_runs
SET total = $1, suggested = $2, skipped = $3, rejected = $4, reject_counts = $5::jsonb,
    failed = $6, token_usage = $7::jsonb, item_outcomes = $8::jsonb
WHERE id = $9`, c.Total, c.Suggested, c.Skipped, c.Rejected, string(rejectJSON), c.Failed, string(tokenJSON), string(itemJSON), id)
	return err
}

// FinishRiskReviewRun ends a running run with a terminal status.
func (s *RiskCalendarStore) FinishRiskReviewRun(ctx context.Context, id int64, status string, c RiskReviewRunCounts, errorCode, errMsg string) error {
	switch status {
	case "completed", "failed", "cancelled":
	default:
		return ErrRiskReviewInvalidInput
	}
	if len(errMsg) > 2000 {
		errMsg = errMsg[:2000]
	}
	rejectRaw := map[string]int{}
	if c.RejectCounts != nil {
		rejectRaw = c.RejectCounts
	}
	tokenRaw := map[string]any{}
	if c.TokenUsage != nil {
		tokenRaw = c.TokenUsage
	}
	rejectJSON, err := json.Marshal(rejectRaw)
	if err != nil {
		return err
	}
	tokenJSON, err := json.Marshal(tokenRaw)
	if err != nil {
		return err
	}
	itemJSON, err := json.Marshal(riskReviewOutcomeJSON(c.ItemOutcomes))
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_review_runs
SET status = $1, total = $2, suggested = $3, skipped = $4, rejected = $5, reject_counts = $6::jsonb,
    failed = $7, token_usage = $8::jsonb, item_outcomes = $9::jsonb, error_code = $10, error = $11,
    finished_at = now(), lease_expires_at = NULL,
    cancelled_at = CASE WHEN $1 = 'cancelled' THEN COALESCE(cancelled_at, now()) ELSE cancelled_at END
WHERE id = $12 AND status IN ('queued', 'running')`,
		status, c.Total, c.Suggested, c.Skipped, c.Rejected, string(rejectJSON), c.Failed, string(tokenJSON),
		string(itemJSON), errorCode, errMsg, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrRiskReviewRunState
	}
	return nil
}

func riskReviewOutcomeJSON(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	return values
}

// RiskReviewRetryMatchIDs returns only the matches whose last outcome was a
// protocol/transport failure or an item-level rejection.
func (s *RiskCalendarStore) RiskReviewRetryMatchIDs(ctx context.Context, runID int64) ([]int64, error) {
	run, err := s.GetRiskReviewRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Status == "queued" || run.Status == "running" {
		return nil, ErrRiskReviewRunState
	}
	ids := make([]int64, 0)
	for raw, outcome := range run.ItemOutcomes {
		if outcome != "failed" && outcome != "rejected" {
			continue
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// CancelRiskReviewRun marks a queued run cancelled immediately, or asks a
// running worker to stop after its current batch.
func (s *RiskCalendarStore) CancelRiskReviewRun(ctx context.Context, id int64, actorUserID *int64) (*RiskReviewRun, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM risk_review_runs WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskReviewRunNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "queued" && status != "running" {
		return nil, ErrRiskReviewRunState
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	if status == "queued" {
		_, err = tx.ExecContext(ctx, `
UPDATE risk_review_runs
SET status = 'cancelled', cancel_requested_at = now(), cancelled_at = now(),
    cancelled_by = $1, finished_at = now(), lease_expires_at = NULL
WHERE id = $2`, actor, id)
	} else {
		_, err = tx.ExecContext(ctx, `
UPDATE risk_review_runs
SET cancel_requested_at = COALESCE(cancel_requested_at, now()), cancelled_by = COALESCE($1, cancelled_by)
WHERE id = $2`, actor, id)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRiskReviewRun(ctx, id)
}

// RiskReviewRunCancelRequested reports whether a running run should stop.
func (s *RiskCalendarStore) RiskReviewRunCancelRequested(ctx context.Context, id int64) (bool, error) {
	var requested bool
	err := s.db.QueryRowContext(ctx, `
SELECT cancel_requested_at IS NOT NULL FROM risk_review_runs WHERE id = $1`, id).Scan(&requested)
	return requested, err
}

// HasActiveRiskReviewRun reports whether an automatic run is already queued or
// running, so the sweep does not pile up identical runs.
func (s *RiskCalendarStore) HasActiveRiskReviewRun(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM risk_review_runs WHERE trigger = 'auto' AND status IN ('queued', 'running'))`).Scan(&exists)
	return exists, err
}

// RiskReviewDailyCallsUsed returns how many model calls have been consumed
// from the current UTC day's global budget. A missing row means zero.
func (s *RiskCalendarStore) RiskReviewDailyCallsUsed(ctx context.Context) (int, error) {
	var used int
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE((
    SELECT calls_used FROM risk_review_daily_usage
    WHERE day = (now() AT TIME ZONE 'UTC')::date AND company_id = 0
), 0)`).Scan(&used)
	return used, err
}

// RiskReviewAutoRunGate reports whether the sweeper may create a new automatic
// AI review run. The returned reason is empty when creation is allowed, or one
// of "active", "cooldown", "recent_failure" when it must wait:
//   - active: an automatic run is already queued or running;
//   - cooldown: an automatic run was created within the since window;
//   - recent_failure: an automatic run finished within the window without a
//     clean completion (failed, budget_exhausted, partial_failures).
//
// The cooldown stops a finished run from immediately waking the sweeper into
// recreating the same candidates in a tight loop.
func (s *RiskCalendarStore) RiskReviewAutoRunGate(ctx context.Context, since time.Time) (string, error) {
	var reason string
	err := s.db.QueryRowContext(ctx, `
SELECT CASE
  WHEN EXISTS (
      SELECT 1 FROM risk_review_runs
      WHERE trigger = 'auto' AND status IN ('queued', 'running')
  ) THEN 'active'
  WHEN EXISTS (
      SELECT 1 FROM risk_review_runs
      WHERE trigger = 'auto' AND created_at > $1
  ) THEN 'cooldown'
  WHEN EXISTS (
      SELECT 1 FROM risk_review_runs
      WHERE trigger = 'auto' AND finished_at > $1
        AND (status <> 'completed' OR error_code <> '')
  ) THEN 'recent_failure'
  ELSE ''
END`, since).Scan(&reason)
	return reason, err
}

// ClaimRiskReviewDailyBudget atomically takes one call slot from the UTC day's
// global budget. It returns false when the limit has already been reached.
func (s *RiskCalendarStore) ClaimRiskReviewDailyBudget(ctx context.Context, limit int) (bool, error) {
	if limit <= 0 {
		return false, nil
	}
	var used int
	err := s.db.QueryRowContext(ctx, `
INSERT INTO risk_review_daily_usage (day, company_id, calls_used)
VALUES ((now() AT TIME ZONE 'UTC')::date, 0, 1)
ON CONFLICT (day, company_id) DO UPDATE
SET calls_used = risk_review_daily_usage.calls_used + 1, updated_at = now()
WHERE risk_review_daily_usage.calls_used < $1
RETURNING calls_used`, limit).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *RiskCalendarStore) AddRiskReviewDailyTokens(ctx context.Context, tokens int64) error {
	if tokens <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_review_daily_usage
SET tokens_used = tokens_used + $1, updated_at = now()
WHERE day = (now() AT TIME ZONE 'UTC')::date AND company_id = 0`, tokens)
	return err
}
