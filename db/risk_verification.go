package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	RiskVerificationSourceKind = "risk_verification"
)

type RiskVerificationRequest struct {
	ID                int64    `json:"id"`
	MatchID           int64    `json:"match_id"`
	CVEID             string   `json:"cve_id,omitempty"`
	AssetRefID        int64    `json:"asset_ref_id"`
	CompanyID         int64    `json:"company_id,omitempty"`
	SuggestionID      *int64   `json:"suggestion_id,omitempty"`
	RequestedBy       *int64   `json:"requested_by,omitempty"`
	Mode              string   `json:"mode"`
	Checks            []string `json:"checks"`
	Status            string   `json:"status"`
	TaskID            *int64   `json:"task_id,omitempty"`
	ObservationID     *int64   `json:"observation_id,omitempty"`
	RetestID          *int64   `json:"retest_id,omitempty"`
	Result            string   `json:"result"`
	ConfirmationLevel string   `json:"confirmation_level"`
	ConclusionNote    string   `json:"conclusion_note"`
	ErrorCode         string   `json:"error_code,omitempty"`
	Error             string   `json:"error,omitempty"`
	DeadlineAt        string   `json:"deadline_at,omitempty"`
	CancelRequestedAt string   `json:"cancel_requested_at,omitempty"`
	CancelledBy       *int64   `json:"cancelled_by,omitempty"`
	CreatedAt         string   `json:"created_at"`
	StartedAt         string   `json:"started_at,omitempty"`
	FinishedAt        string   `json:"finished_at,omitempty"`
}

type RiskVerificationRequestInput struct {
	MatchID        int64
	SuggestionID   *int64
	RequestedBy    *int64
	Mode           string
	Checks         []string
	IdempotencyKey string
	Deadline       time.Time
	// MaxQueued bounds the number of queued requests; concurrency is enforced
	// by the dispatcher when it claims rows.
	MaxQueued int
}

type RiskVerificationTaskRef struct {
	RequestID int64
	TaskID    int64
}

type RiskVerificationTaskState struct {
	RequestID  int64
	TaskID     int64
	TaskStatus string
}

// RiskAutoVerificationCandidate is an active, fresh verify recommendation from
// an active match of a company with an authorization window. The server still
// validates the concrete target against the authorization scope before it
// creates anything.
type RiskAutoVerificationCandidate struct {
	MatchID          int64
	CompanyID        int64
	SuggestionID     int64
	Source           string
	VerificationPlan string
}

const riskVerificationSelect = `
SELECT r.id, r.match_id, COALESCE(m.cve_id, ''), r.asset_ref_id, COALESCE(r.company_id, 0),
       COALESCE(r.suggestion_id, 0), COALESCE(r.requested_by, 0), r.mode, r.checks::text, r.status,
       COALESCE(r.task_id, 0), COALESCE(r.observation_id, 0), COALESCE(r.retest_id, 0),
       r.result, r.confirmation_level, r.conclusion_note, r.error_code, r.error,
       COALESCE(to_char(r.deadline_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(r.cancel_requested_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(r.cancelled_by, 0),
       to_char(r.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       COALESCE(to_char(r.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(r.finished_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')
FROM risk_verification_requests r
LEFT JOIN risk_intel_matches m ON m.id = r.match_id`

func scanRiskVerificationRequest(scanner interface{ Scan(dest ...any) error }) (*RiskVerificationRequest, error) {
	var out RiskVerificationRequest
	var checks string
	var suggestionID, requestedBy, taskID, observationID, retestID, cancelledBy int64
	if err := scanner.Scan(&out.ID, &out.MatchID, &out.CVEID, &out.AssetRefID, &out.CompanyID,
		&suggestionID, &requestedBy, &out.Mode, &checks, &out.Status,
		&taskID, &observationID, &retestID, &out.Result, &out.ConfirmationLevel, &out.ConclusionNote,
		&out.ErrorCode, &out.Error, &out.DeadlineAt, &out.CancelRequestedAt, &cancelledBy,
		&out.CreatedAt, &out.StartedAt, &out.FinishedAt); err != nil {
		return nil, err
	}
	out.Checks = []string{}
	_ = json.Unmarshal([]byte(checks), &out.Checks)
	if out.Checks == nil {
		out.Checks = []string{}
	}
	setInt := func(v int64) *int64 {
		if v <= 0 {
			return nil
		}
		x := v
		return &x
	}
	out.SuggestionID = setInt(suggestionID)
	out.RequestedBy = setInt(requestedBy)
	out.TaskID = setInt(taskID)
	out.ObservationID = setInt(observationID)
	out.RetestID = setInt(retestID)
	out.CancelledBy = setInt(cancelledBy)
	return &out, nil
}

// CreateRiskVerificationRequest creates one queued request per match. Repeated
// idempotency keys and an existing queued/running request return the existing
// row instead of creating a duplicate.
func (s *RiskCalendarStore) CreateRiskVerificationRequest(ctx context.Context, in RiskVerificationRequestInput) (*RiskVerificationRequest, error) {
	req, _, err := s.CreateRiskVerificationRequestWithResult(ctx, in)
	return req, err
}

// CreateRiskVerificationRequestWithResult distinguishes a newly queued row
// from idempotent reuse for batch callers.
func (s *RiskCalendarStore) CreateRiskVerificationRequestWithResult(ctx context.Context, in RiskVerificationRequestInput) (*RiskVerificationRequest, bool, error) {
	in.Mode = strings.TrimSpace(in.Mode)
	if in.Mode == "" {
		in.Mode = "detect_only"
	}
	if in.Mode != "detect_only" && in.Mode != "template_scan" {
		return nil, false, ErrRiskReviewInvalidInput
	}
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.Checks == nil {
		in.Checks = []string{}
	}
	if in.Deadline.IsZero() {
		in.Deadline = time.Now().UTC().Add(30 * time.Minute)
	}
	checksRaw, err := json.Marshal(in.Checks)
	if err != nil {
		return nil, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var cveID string
	var assetRefID, companyID int64
	var active bool
	err = tx.QueryRowContext(ctx, `
SELECT m.cve_id, m.asset_ref_id, COALESCE(sc.company_id, 0), m.active
FROM risk_intel_matches m
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.id = $1
FOR UPDATE OF m`, in.MatchID).Scan(&cveID, &assetRefID, &companyID, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRiskMatchNotFound
	}
	if err != nil {
		return nil, false, err
	}
	if !active {
		return nil, false, fmt.Errorf("%w: match is not active", ErrRiskVerificationState)
	}
	var actor int64
	if in.RequestedBy != nil {
		actor = *in.RequestedBy
	}
	if in.IdempotencyKey != "" {
		existing, err := scanRiskVerificationRequest(tx.QueryRowContext(ctx, riskVerificationSelect+`
WHERE r.idempotency_key = $1 AND COALESCE(r.requested_by, 0) = $2
ORDER BY r.id DESC LIMIT 1`, in.IdempotencyKey, actor))
		if err == nil {
			if err := tx.Commit(); err != nil {
				return nil, false, err
			}
			return existing, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	if in.SuggestionID != nil && *in.SuggestionID > 0 {
		var owner int64
		var status string
		err := tx.QueryRowContext(ctx, `SELECT match_id, status FROM risk_review_suggestions WHERE id = $1`, *in.SuggestionID).Scan(&owner, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrRiskReviewSuggestionNotFound
		}
		if err != nil {
			return nil, false, err
		}
		if owner != in.MatchID {
			return nil, false, ErrRiskReviewSuggestionMismatch
		}
		if status != "active" {
			return nil, false, ErrRiskReviewSuggestionState
		}
	}
	existing, err := scanRiskVerificationRequest(tx.QueryRowContext(ctx, riskVerificationSelect+`
WHERE r.match_id = $1 AND r.status IN ('queued', 'running')
ORDER BY r.id DESC LIMIT 1`, in.MatchID))
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	if in.MaxQueued > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7327745011)`); err != nil {
			return nil, false, err
		}
		var queuedCount int
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_verification_requests WHERE status = 'queued'`).Scan(&queuedCount); err != nil {
			return nil, false, err
		}
		if queuedCount >= in.MaxQueued {
			return nil, false, ErrRiskVerificationLimit
		}
	}
	var company any
	if companyID > 0 {
		company = companyID
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO risk_verification_requests
    (match_id, asset_ref_id, company_id, suggestion_id, requested_by, idempotency_key,
     mode, checks, status, deadline_at, deadline_window_seconds)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,'queued',$9,
        CASE WHEN $9::timestamptz IS NULL THEN NULL
             ELSE GREATEST(1, ROUND(EXTRACT(EPOCH FROM ($9::timestamptz - now())))::int) END)
RETURNING id`, in.MatchID, assetRefID, company, in.SuggestionID, in.RequestedBy, in.IdempotencyKey,
		in.Mode, string(checksRaw), in.Deadline).Scan(&id)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	req, err := s.GetRiskVerificationRequest(ctx, id)
	if err != nil {
		return nil, false, err
	}
	return req, true, nil
}

func (s *RiskCalendarStore) GetRiskVerificationRequest(ctx context.Context, id int64) (*RiskVerificationRequest, error) {
	req, err := scanRiskVerificationRequest(s.db.QueryRowContext(ctx, riskVerificationSelect+` WHERE r.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	return req, err
}

func (s *RiskCalendarStore) ListRiskVerificationRequestsByMatch(ctx context.Context, matchID int64, limit int) ([]RiskVerificationRequest, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, riskVerificationSelect+`
WHERE r.match_id = $1 ORDER BY r.id DESC LIMIT $2`, matchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskVerificationRequest{}
	for rows.Next() {
		req, err := scanRiskVerificationRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *req)
	}
	return out, rows.Err()
}

func (s *RiskCalendarStore) AttachTaskToRiskVerificationRequest(ctx context.Context, id, taskID int64) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_verification_requests
SET task_id = $1, status = CASE WHEN status = 'queued' THEN 'running' ELSE status END,
    started_at = CASE WHEN status = 'queued' THEN COALESCE(started_at, now()) ELSE started_at END,
    deadline_at = CASE WHEN status = 'queued' AND deadline_at IS NOT NULL
                       THEN now() + make_interval(secs => COALESCE(deadline_window_seconds, 1800))
                       ELSE deadline_at END
WHERE id = $2 AND status IN ('queued', 'running')`, taskID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrRiskVerificationState
	}
	return nil
}

// CancelRiskVerificationRequest cancels a queued/running request. The caller
// cancels the attached task after the row is terminal, so a late completion
// callback sees a non-running state and is ignored.
func (s *RiskCalendarStore) CancelRiskVerificationRequest(ctx context.Context, id int64, actorUserID *int64) (*RiskVerificationRequest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM risk_verification_requests WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "queued" && status != "running" {
		return nil, ErrRiskVerificationState
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_verification_requests
SET status = 'cancelled', cancel_requested_at = now(), cancelled_by = $1,
    error_code = 'cancelled_by_user', error = 'cancelled by operator', finished_at = now()
WHERE id = $2`, actor, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRiskVerificationRequest(ctx, id)
}

// CompleteRiskVerificationRequest moves a still-running request to completed.
// It fails with ErrRiskVerificationState when the request was cancelled or
// timed out first, which is how late task callbacks are ignored.
func (s *RiskCalendarStore) CompleteRiskVerificationRequest(ctx context.Context, id int64, result, level string, observationID int64, retestID *int64, note string) (*RiskVerificationRequest, error) {
	if observationID <= 0 {
		return nil, ErrRiskReviewInvalidInput
	}
	if result != "confirmed" && result != "not_reproduced" && result != "inconclusive" {
		return nil, ErrRiskReviewInvalidInput
	}
	if result == "confirmed" {
		if level != "present" && level != "exploited" {
			return nil, ErrRiskReviewInvalidInput
		}
	} else if level != "" {
		return nil, ErrRiskReviewInvalidInput
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM risk_verification_requests WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "running" {
		return nil, ErrRiskVerificationState
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_verification_requests
SET status = 'completed', result = $1, confirmation_level = $2, observation_id = $3,
    retest_id = $4, conclusion_note = $5, finished_at = now()
WHERE id = $6 AND status = 'running'`, result, level, observationID, retestID, riskTruncateRunes(strings.TrimSpace(note), 1000), id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRiskVerificationRequest(ctx, id)
}

func (s *RiskCalendarStore) FailRiskVerificationRequest(ctx context.Context, id int64, errorCode, message string) error {
	if strings.TrimSpace(errorCode) == "" {
		errorCode = "tool_error"
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_verification_requests
SET status = 'failed', error_code = $1, error = $2, finished_at = now()
WHERE id = $3 AND status IN ('queued', 'running')`, errorCode, riskTruncateRunes(message, 1000), id)
	return err
}

// ExpireRiskVerificationRequests marks timed-out running requests failed and
// returns those with an attached task so the caller can cancel it. A running
// request gets its full window from the moment it was claimed; a queued row is
// only expired after spending a day in the queue so a backlog or a restart no
// longer kills requests that never started.
func (s *RiskCalendarStore) ExpireRiskVerificationRequests(ctx context.Context) ([]RiskVerificationTaskRef, error) {
	rows, err := s.db.QueryContext(ctx, `
UPDATE risk_verification_requests
SET status = 'failed', error_code = 'deadline_exceeded', error = 'verification request deadline exceeded',
    finished_at = now()
WHERE (status = 'running' AND deadline_at IS NOT NULL AND deadline_at < now())
   OR (status = 'queued' AND deadline_at IS NOT NULL AND created_at < now() - interval '24 hours')
RETURNING id, COALESCE(task_id, 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskVerificationTaskRef{}
	for rows.Next() {
		var ref RiskVerificationTaskRef
		if err := rows.Scan(&ref.RequestID, &ref.TaskID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// ListRiskVerificationTerminalTasks lists running requests whose task already
// reached a terminal status, so the reconciler can complete or fail them.
func (s *RiskCalendarStore) ListRiskVerificationTerminalTasks(ctx context.Context) ([]RiskVerificationTaskState, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT r.id, r.task_id, t.status
FROM risk_verification_requests r
JOIN tasks t ON t.id = r.task_id
WHERE r.status = 'running' AND t.status IN ('done', 'failed', 'timeout')
ORDER BY r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskVerificationTaskState{}
	for rows.Next() {
		var item RiskVerificationTaskState
		if err := rows.Scan(&item.RequestID, &item.TaskID, &item.TaskStatus); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertRiskVerificationObservation stores the single aggregated observation
// for a request. source_id and method are server-owned, so multiple checks in
// one request never collide on (asset_ref_id, source_kind, source_id, method).
func (s *RiskCalendarStore) UpsertRiskVerificationObservation(ctx context.Context, requestID int64, evidence map[string]any) (int64, error) {
	if evidence == nil {
		evidence = map[string]any{}
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var assetRefID, ownerScopeID int64
	var mode, status string
	// Lock the request row so a concurrent cancel/expire cannot commit
	// between the status check and the observation INSERT.
	err = tx.QueryRowContext(ctx, `
SELECT r.asset_ref_id, ref.owner_scope_id, r.mode, r.status
FROM risk_verification_requests r
JOIN asset_refs ref ON ref.id = r.asset_ref_id
WHERE r.id = $1
FOR UPDATE OF r`, requestID).Scan(&assetRefID, &ownerScopeID, &mode, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRiskVerificationNotFound
	}
	if err != nil {
		return 0, err
	}
	if status != "queued" && status != "running" {
		return 0, ErrRiskVerificationState
	}
	sourceID := fmt.Sprintf("risk-verification:%d", requestID)
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO asset_observations
    (owner_scope_id, asset_ref_id, source_kind, source_id, method, confidence, first_seen, last_seen, evidence)
VALUES ($1,$2,$3,$4,$5,1,now(),now(),$6::jsonb)
ON CONFLICT (asset_ref_id, source_kind, source_id, method) DO UPDATE SET
    confidence = EXCLUDED.confidence,
    last_seen = now(),
    evidence = EXCLUDED.evidence
RETURNING id`, ownerScopeID, assetRefID, RiskVerificationSourceKind, sourceID, mode, string(raw)).Scan(&id)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

type RiskVerificationObservation struct {
	ID       int64
	Evidence []byte
}

func (s *RiskCalendarStore) GetRiskVerificationObservation(ctx context.Context, requestID int64) (*RiskVerificationObservation, error) {
	var out RiskVerificationObservation
	var evidence string
	err := s.db.QueryRowContext(ctx, `
SELECT o.id, o.evidence::text
FROM risk_verification_requests r
JOIN asset_observations o
  ON o.asset_ref_id = r.asset_ref_id
 AND o.source_kind = 'risk_verification'
 AND o.source_id = 'risk-verification:' || r.id::text
 AND o.method = r.mode
WHERE r.id = $1`, requestID).Scan(&out.ID, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	out.Evidence = []byte(evidence)
	return &out, nil
}

type RiskVerificationCheck struct {
	Check   string          `json:"check"`
	Outcome string          `json:"outcome"`
	Details json.RawMessage `json:"details,omitempty"`
}

type RiskVerificationObservationEvidence struct {
	Checks  []RiskVerificationCheck `json:"checks"`
	Summary string                  `json:"summary,omitempty"`
}

// AggregateRiskVerificationObservation derives the request result and
// confirmation level deterministically from check outcomes.
func AggregateRiskVerificationObservation(raw []byte) (result, level string, err error) {
	var ev RiskVerificationObservationEvidence
	if err := json.Unmarshal(raw, &ev); err != nil {
		return "", "", fmt.Errorf("invalid verification evidence: %w", err)
	}
	if len(ev.Checks) == 0 {
		return "", "", errors.New("verification evidence has no checks")
	}
	exploited := false
	present := false
	allNoMatch := true
	for _, check := range ev.Checks {
		switch check.Outcome {
		case "matched_exploited":
			exploited = true
			allNoMatch = false
		case "matched_present":
			present = true
			allNoMatch = false
		case "no_match":
		default:
			allNoMatch = false
		}
	}
	switch {
	case exploited:
		return "confirmed", "exploited", nil
	case present:
		return "confirmed", "present", nil
	case allNoMatch:
		return "not_reproduced", "", nil
	default:
		return "inconclusive", "", nil
	}
}

func riskEvidenceRank(level string) int {
	switch level {
	case "fingerprint_matched":
		return 1
	case "confirmed_present":
		return 2
	case "confirmed_exploited":
		return 3
	}
	return 0
}

// ApplyRiskVerificationEvidence is the deterministic evidence write-back for a
// completed verification request. It never changes triage_state, is monotonic,
// and is idempotent when the mapped axes already match the current row.
func (s *RiskCalendarStore) ApplyRiskVerificationEvidence(ctx context.Context, requestID int64) (*RiskIntelQueueItem, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var matchID, assetRefID, taskID, observationID, retestID, suggestionID int64
	var result, level, status string
	err = tx.QueryRowContext(ctx, `
SELECT match_id, asset_ref_id, COALESCE(task_id, 0), COALESCE(observation_id, 0), COALESCE(retest_id, 0),
       COALESCE(suggestion_id, 0), result, confirmation_level, status
FROM risk_verification_requests WHERE id = $1 FOR UPDATE`, requestID).
		Scan(&matchID, &assetRefID, &taskID, &observationID, &retestID, &suggestionID, &result, &level, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRiskVerificationNotFound
	}
	if err != nil {
		return nil, false, err
	}
	if status != "completed" || result == "" || observationID <= 0 {
		return nil, false, fmt.Errorf("%w: verification is not completed with evidence", ErrRiskVerificationState)
	}
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return nil, false, err
	}
	targetEvidence := current.Evidence
	targetExploit := current.Exploitability
	refKind := "component"
	refID := observationID
	switch result {
	case "confirmed":
		if level == "exploited" {
			targetEvidence = "confirmed_exploited"
			targetExploit = "verified"
			if retestID > 0 {
				refKind = "verification"
				refID = retestID
			}
		} else {
			if riskEvidenceRank("confirmed_present") > riskEvidenceRank(current.Evidence) {
				targetEvidence = "confirmed_present"
			}
			if current.Exploitability == "not_tested" {
				targetExploit = "inconclusive"
			}
		}
	case "not_reproduced":
		if current.Exploitability != "verified" {
			targetExploit = "failed"
		}
	case "inconclusive":
		if current.Exploitability == "not_tested" {
			targetExploit = "inconclusive"
		}
	default:
		return nil, false, ErrRiskReviewInvalidInput
	}
	if err := validateRiskEvidenceReferenceTx(tx, refKind, refID, assetRefID); err != nil {
		return nil, false, err
	}
	if targetEvidence == current.Evidence && targetExploit == current.Exploitability {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		detail, err := s.GetMatch(ctx, matchID)
		if err != nil {
			return nil, false, err
		}
		return &detail.Match, false, nil
	}
	reason := fmt.Sprintf("risk verification: %s/%s", result, level)
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches
SET evidence_level = $1, exploitability_state = $2, revision = revision + 1
WHERE id = $3 AND revision = $4`, targetEvidence, targetExploit, matchID, current.Revision); err != nil {
		return nil, false, err
	}
	var taskRef, suggestionRef any
	if taskID > 0 {
		taskRef = taskID
	}
	if suggestionID > 0 {
		suggestionRef = suggestionID
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_match_events
    (match_id, cve_id, asset_ref_id, event_kind, from_evidence_level, to_evidence_level,
     from_exploitability_state, to_exploitability_state, reference_kind, reference_id,
     reason, actor_user_id, actor_kind, task_id, suggestion_id)
VALUES ($1,$2,$3,'evidence',$4,$5,$6,$7,$8,$9,$10,NULL,'agent',$11,$12)`,
		matchID, current.CVEID, current.AssetRefID, current.Evidence, targetEvidence,
		current.Exploitability, targetExploit, refKind, refID, reason, taskRef, suggestionRef); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	detail, err := s.GetMatch(ctx, matchID)
	if err != nil {
		return nil, false, err
	}
	return &detail.Match, true, nil
}

// RiskVerificationTarget is the server-resolved probe target for a verification
// request. The caller never accepts a target from the API or the model.
type RiskVerificationTarget struct {
	RequestID      int64
	MatchID        int64
	AssetRefID     int64
	CompanyID      int64
	Status         string
	Mode           string
	Checks         []string
	URL            string
	IP             string
	Port           int
	CVEProduct     string
	ServiceProduct string
	ServiceVersion string
	Technologies   []string
	WebServer      string
	AppName        string
	ServiceName    string
}

func (s *RiskCalendarStore) GetRiskVerificationTarget(ctx context.Context, requestID int64) (*RiskVerificationTarget, error) {
	var out RiskVerificationTarget
	var checks, technologies string
	err := s.db.QueryRowContext(ctx, `
SELECT r.id, r.match_id, r.asset_ref_id, COALESCE(r.company_id, 0), r.status, r.mode, r.checks::text,
       COALESCE(a.url, ''), COALESCE(a.ip, ''), COALESCE(a.port, 0),
       COALESCE(c.product, ''), COALESCE(a.service_product, ''), COALESCE(a.service_version, ''),
       COALESCE(array_to_json(a.technologies)::text, '[]'),
       COALESCE(a.web_server, ''), COALESCE(a.app_name, ''), COALESCE(a.service_name, '')
FROM risk_verification_requests r
JOIN risk_intel_matches m ON m.id = r.match_id
JOIN asset_refs ref ON ref.id = r.asset_ref_id
LEFT JOIN assets a ON ref.plane = 'external' AND a.id = ref.local_id
LEFT JOIN risk_intel_cves c ON c.cve_id = m.cve_id
WHERE r.id = $1`, requestID).Scan(&out.RequestID, &out.MatchID, &out.AssetRefID, &out.CompanyID,
		&out.Status, &out.Mode, &checks, &out.URL, &out.IP, &out.Port,
		&out.CVEProduct, &out.ServiceProduct, &out.ServiceVersion, &technologies,
		&out.WebServer, &out.AppName, &out.ServiceName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	out.Checks = []string{}
	_ = json.Unmarshal([]byte(checks), &out.Checks)
	out.Technologies = []string{}
	_ = json.Unmarshal([]byte(technologies), &out.Technologies)
	return &out, nil
}

func (s *RiskCalendarStore) GetRiskVerificationRequestByTaskID(ctx context.Context, taskID int64) (*RiskVerificationRequest, error) {
	req, err := scanRiskVerificationRequest(s.db.QueryRowContext(ctx, riskVerificationSelect+`
WHERE r.task_id = $1 ORDER BY r.id DESC LIMIT 1`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskVerificationNotFound
	}
	return req, err
}

func (s *RiskCalendarStore) CountActiveRiskVerificationRequests(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(DISTINCT task_id) + COUNT(*) FILTER (WHERE task_id IS NULL)
FROM risk_verification_requests
WHERE status = 'running'`).Scan(&count)
	return count, err
}

// CountActiveRiskVerificationRequestsForTask reports how many queued/running
// requests still depend on a shared verification task.
func (s *RiskCalendarStore) CountActiveRiskVerificationRequestsForTask(ctx context.Context, taskID int64) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_verification_requests
WHERE task_id = $1 AND status IN ('queued', 'running')`, taskID).Scan(&count)
	return count, err
}

func (s *RiskCalendarStore) CountQueuedRiskVerificationRequests(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_verification_requests WHERE status = 'queued'`).Scan(&count)
	return count, err
}

func (s *RiskCalendarStore) RequeueOrphanedRiskVerificationRequests(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_verification_requests
SET status = 'queued', started_at = NULL
WHERE status = 'running' AND task_id IS NULL
  AND started_at IS NOT NULL AND started_at < now() - interval '1 minute'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ClaimRiskVerificationRequests atomically moves up to limit queued rows to
// running. SKIP LOCKED makes the transition safe when more than one control
// plane instance happens to run the dispatcher.
func (s *RiskCalendarStore) ClaimRiskVerificationRequests(ctx context.Context, limit int) ([]*RiskVerificationRequest, error) {
	if limit <= 0 {
		return []*RiskVerificationRequest{}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
WITH picked AS (
    SELECT id
    FROM risk_verification_requests
    WHERE status = 'queued'
      AND (deadline_at IS NULL OR created_at > now() - interval '24 hours')
    ORDER BY id
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
UPDATE risk_verification_requests r
SET status = 'running', started_at = COALESCE(r.started_at, now()),
    deadline_at = CASE WHEN r.deadline_at IS NULL THEN NULL
                       ELSE now() + make_interval(secs => COALESCE(r.deadline_window_seconds, 1800)) END
FROM picked
WHERE r.id = picked.id
RETURNING r.id`, limit)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]*RiskVerificationRequest, 0, len(ids))
	for _, id := range ids {
		req, err := s.GetRiskVerificationRequest(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, nil
}

// ClaimRiskVerificationRequestsByGroup claims queued read-only verifications
// in asset-sized batches: at most maxGroups (company_id, asset_ref_id) groups,
// with at most maxPerGroup requests per group. Requests in one group share a
// single verification task so several CVEs against the same asset do not fan
// out into one task per CVE. A group that already has a running request or one
// bound to a task is skipped so batches for the same asset run one at a time.
func (s *RiskCalendarStore) ClaimRiskVerificationRequestsByGroup(ctx context.Context, maxGroups, maxPerGroup int) ([]*RiskVerificationRequest, error) {
	if maxGroups <= 0 {
		return []*RiskVerificationRequest{}, nil
	}
	if maxPerGroup <= 0 {
		maxPerGroup = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
WITH locked AS (
    SELECT v.id, COALESCE(v.company_id, 0) AS company_key, v.asset_ref_id
    FROM risk_verification_requests v
    WHERE v.status = 'queued'
      AND (v.deadline_at IS NULL OR v.created_at > now() - interval '24 hours')
      AND NOT EXISTS (
          SELECT 1 FROM risk_verification_requests active
          WHERE active.asset_ref_id = v.asset_ref_id
            AND COALESCE(active.company_id, 0) = COALESCE(v.company_id, 0)
            AND active.status IN ('queued', 'running')
            AND (active.status = 'running' OR active.task_id IS NOT NULL)
      )
    ORDER BY v.id
    FOR UPDATE OF v SKIP LOCKED
),
grouped AS (
    SELECT id, company_key, asset_ref_id,
           min(id) OVER (PARTITION BY company_key, asset_ref_id) AS group_first_id
    FROM locked
),
ranked AS (
    SELECT id,
           dense_rank() OVER (ORDER BY group_first_id) AS group_rank,
           row_number() OVER (PARTITION BY company_key, asset_ref_id ORDER BY id) AS group_position
    FROM grouped
),
picked AS (
    SELECT id FROM ranked WHERE group_rank <= $1 AND group_position <= $2
)
UPDATE risk_verification_requests r
SET status = 'running', started_at = COALESCE(r.started_at, now()),
    deadline_at = CASE WHEN r.deadline_at IS NULL THEN NULL
                       ELSE now() + make_interval(secs => COALESCE(r.deadline_window_seconds, 1800)) END
FROM picked
WHERE r.id = picked.id
RETURNING r.id`, maxGroups, maxPerGroup)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	out := make([]*RiskVerificationRequest, 0, len(ids))
	for _, id := range ids {
		req, err := s.GetRiskVerificationRequest(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, nil
}

// AttachTaskToRiskVerificationRequests binds the still-active requests in a
// claimed batch to one shared verification task and reports how many rows were
// attached. A request may be cancelled or expired between claim and attach, so
// a partial attach is valid and the remaining requests continue on the task.
func (s *RiskCalendarStore) AttachTaskToRiskVerificationRequests(ctx context.Context, ids []int64, taskID int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_verification_requests
SET task_id = $1, status = CASE WHEN status = 'queued' THEN 'running' ELSE status END,
    started_at = CASE WHEN status = 'queued' THEN COALESCE(started_at, now()) ELSE started_at END,
    deadline_at = CASE WHEN status = 'queued' AND deadline_at IS NOT NULL
                       THEN now() + make_interval(secs => COALESCE(deadline_window_seconds, 1800))
                       ELSE deadline_at END
WHERE id = ANY($2::bigint[]) AND status IN ('queued', 'running')`, taskID, int64Array(ids))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ListRiskVerificationRequestsByTaskID returns the still-running requests that
// share a verification task.
func (s *RiskCalendarStore) ListRiskVerificationRequestsByTaskID(ctx context.Context, taskID int64) ([]*RiskVerificationRequest, error) {
	rows, err := s.db.QueryContext(ctx, riskVerificationSelect+`
WHERE r.task_id = $1 AND r.status = 'running'
ORDER BY r.id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*RiskVerificationRequest{}
	for rows.Next() {
		req, err := scanRiskVerificationRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

func (s *RiskCalendarStore) RiskVerificationRequestStatus(ctx context.Context, requestID int64) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM risk_verification_requests WHERE id = $1`, requestID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRiskVerificationNotFound
	}
	return status, err
}

func (s *RiskCalendarStore) GetActiveRiskVerificationRequestByMatch(ctx context.Context, matchID int64) (*RiskVerificationRequest, error) {
	req, err := scanRiskVerificationRequest(s.db.QueryRowContext(ctx, riskVerificationSelect+`
WHERE r.match_id = $1 AND r.status IN ('queued', 'running') ORDER BY r.id DESC LIMIT 1`, matchID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return req, err
}

// ListRiskAutoVerificationCandidates returns fresh "verify" recommendations
// that have not already had a verification request created for the same
// suggestion. AI suggestions win over rule suggestions for the same match.
func (s *RiskCalendarStore) ListRiskAutoVerificationCandidates(ctx context.Context, limit int) ([]RiskAutoVerificationCandidate, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
WITH fresh AS (
    SELECT DISTINCT ON (s.match_id)
           s.match_id, s.id, s.source, s.verification_plan
    FROM risk_review_suggestions s
    JOIN risk_intel_matches m ON m.id = s.match_id
    WHERE s.status = 'active'
      AND m.active
      AND m.review_facts_digest <> ''
      AND s.facts_digest = m.review_facts_digest
      AND s.verdict IN ('likely_affected', 'needs_verification')
      AND s.recommended_action = 'verify'
      AND NOT EXISTS (
          SELECT 1 FROM risk_verification_requests v
          WHERE v.match_id = s.match_id AND v.created_at >= s.created_at
      )
    ORDER BY s.match_id, CASE s.source WHEN 'ai' THEN 0 ELSE 1 END, s.created_at DESC, s.id DESC
)
SELECT f.match_id, COALESCE(sc.company_id, 0), f.id, f.source, COALESCE(f.verification_plan::text, '')
FROM fresh f
JOIN risk_intel_matches m ON m.id = f.match_id
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE r.plane = 'external'
  AND sc.kind = 'company' AND COALESCE(sc.company_id, 0) > 0
  AND EXISTS (
      SELECT 1 FROM company_authorizations a
      WHERE a.company_id = sc.company_id
        AND a.status = 'active'
        AND a.starts_at <= now()
        AND a.ends_at > now()
  )
  AND EXISTS (
      SELECT 1 FROM company_scope cs
      WHERE cs.company_id = sc.company_id
        AND cs.approved_by_operator
        AND cs.kind IN ('domain', 'ip', 'cidr')
  )
ORDER BY CASE f.source WHEN 'ai' THEN 0 ELSE 1 END, f.match_id
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskAutoVerificationCandidate{}
	for rows.Next() {
		var item RiskAutoVerificationCandidate
		if err := rows.Scan(&item.MatchID, &item.CompanyID, &item.SuggestionID, &item.Source, &item.VerificationPlan); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
