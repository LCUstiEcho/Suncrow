package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	ErrRiskValidationNotFound = errors.New("risk validation job not found")
	ErrRiskValidationState    = errors.New("risk validation job is not in a valid state")
	ErrRiskValidationLimit    = errors.New("risk validation queue limit reached")
)

type RiskValidationJob struct {
	ID                int64  `json:"id"`
	MatchID           int64  `json:"match_id"`
	CVEID             string `json:"cve_id"`
	AssetRefID        int64  `json:"asset_ref_id"`
	CompanyID         int64  `json:"company_id,omitempty"`
	SuggestionID      *int64 `json:"suggestion_id,omitempty"`
	ScanJobID         *int64 `json:"scan_job_id,omitempty"`
	ScanProfileID     *int64 `json:"scan_profile_id,omitempty"`
	TemplateID        string `json:"template_id"`
	RequestedBy       *int64 `json:"requested_by,omitempty"`
	Status            string `json:"status"`
	Result            string `json:"result"`
	ConfirmationLevel string `json:"confirmation_level"`
	ConclusionNote    string `json:"conclusion_note"`
	ErrorCode         string `json:"error_code,omitempty"`
	Error             string `json:"error,omitempty"`
	DeadlineAt        string `json:"deadline_at,omitempty"`
	CreatedAt         string `json:"created_at"`
	StartedAt         string `json:"started_at,omitempty"`
	FinishedAt        string `json:"finished_at,omitempty"`
}

type RiskValidationJobInput struct {
	MatchID        int64
	SuggestionID   *int64
	TemplateID     string
	RequestedBy    *int64
	Mode           string
	Checks         []string
	IdempotencyKey string
	Deadline       time.Time
	MaxQueued      int
}

type RiskValidationScanRef struct {
	ValidationID int64
	ScanJobID    int64
}

type RiskValidationScanState struct {
	ValidationID    int64
	ScanJobID       int64
	ScanStatus      string
	ScanError       string
	FailedWorkItems int
	FailedWorkError string
}

const riskValidationSelect = `
SELECT v.id, v.match_id, v.cve_id, v.asset_ref_id, COALESCE(v.company_id, 0),
       COALESCE(v.suggestion_id, 0), COALESCE(v.scan_job_id, 0), COALESCE(v.scan_profile_id, 0),
       v.template_id, COALESCE(v.requested_by, 0), v.status, v.result, v.confirmation_level,
       v.conclusion_note, v.error_code, v.error,
       COALESCE(to_char(v.deadline_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       to_char(v.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       COALESCE(to_char(v.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(v.finished_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')
FROM risk_validation_jobs v`

func scanRiskValidationJob(scanner interface{ Scan(dest ...any) error }) (*RiskValidationJob, error) {
	var (
		out                                       RiskValidationJob
		suggestionID, scanJobID, profileID, actor int64
	)
	if err := scanner.Scan(&out.ID, &out.MatchID, &out.CVEID, &out.AssetRefID, &out.CompanyID,
		&suggestionID, &scanJobID, &profileID, &out.TemplateID, &actor,
		&out.Status, &out.Result, &out.ConfirmationLevel, &out.ConclusionNote,
		&out.ErrorCode, &out.Error, &out.DeadlineAt, &out.CreatedAt, &out.StartedAt, &out.FinishedAt); err != nil {
		return nil, err
	}
	ptr := func(id int64) *int64 {
		if id <= 0 {
			return nil
		}
		value := id
		return &value
	}
	out.SuggestionID = ptr(suggestionID)
	out.ScanJobID = ptr(scanJobID)
	out.ScanProfileID = ptr(profileID)
	out.RequestedBy = ptr(actor)
	return &out, nil
}

func (s *RiskCalendarStore) GetRiskValidationJob(ctx context.Context, id int64) (*RiskValidationJob, error) {
	job, err := scanRiskValidationJob(s.db.QueryRowContext(ctx, riskValidationSelect+` WHERE v.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskValidationNotFound
	}
	return job, err
}

func (s *RiskCalendarStore) ListRiskValidationJobsByMatch(ctx context.Context, matchID int64, limit int) ([]RiskValidationJob, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, riskValidationSelect+`
WHERE v.match_id = $1 ORDER BY v.id DESC LIMIT $2`, matchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskValidationJob{}
	for rows.Next() {
		job, err := scanRiskValidationJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *job)
	}
	return out, rows.Err()
}

// CreateRiskValidationJob enqueues one externally-triggered POC validation.
// The caller owns the policy checks (feature switch, template availability and
// authorization); this method provides the transactional uniqueness and queue
// capacity guarantees.
func (s *RiskCalendarStore) CreateRiskValidationJob(ctx context.Context, in RiskValidationJobInput) (*RiskValidationJob, bool, error) {
	in.TemplateID = strings.ToUpper(strings.TrimSpace(in.TemplateID))
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.TemplateID == "" {
		return nil, false, fmt.Errorf("%w: template id is required", ErrRiskReviewInvalidInput)
	}
	if in.Deadline.IsZero() {
		in.Deadline = time.Now().UTC().Add(30 * time.Minute)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var cveID, triage string
	var assetRefID, companyID int64
	var active bool
	err = tx.QueryRowContext(ctx, `
SELECT m.cve_id, m.asset_ref_id, COALESCE(sc.company_id, 0), m.active, m.triage_state
FROM risk_intel_matches m
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.id = $1
FOR UPDATE OF m`, in.MatchID).Scan(&cveID, &assetRefID, &companyID, &active, &triage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRiskMatchNotFound
	}
	if err != nil {
		return nil, false, err
	}
	if !active || triage == "ignored" || triage == "closed" {
		return nil, false, ErrRiskValidationState
	}
	var actor int64
	if in.RequestedBy != nil {
		actor = *in.RequestedBy
	}
	if in.IdempotencyKey != "" {
		existing, err := scanRiskValidationJob(tx.QueryRowContext(ctx, riskValidationSelect+`
WHERE v.idempotency_key = $1 AND COALESCE(v.requested_by, 0) = $2
ORDER BY v.id DESC LIMIT 1`, in.IdempotencyKey, actor))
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
	existing, err := scanRiskValidationJob(tx.QueryRowContext(ctx, riskValidationSelect+`
WHERE v.match_id = $1 AND v.status IN ('queued', 'running')
ORDER BY v.id DESC LIMIT 1`, in.MatchID))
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
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7327745012)`); err != nil {
			return nil, false, err
		}
		var queued int
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_validation_jobs WHERE status = 'queued'`).Scan(&queued); err != nil {
			return nil, false, err
		}
		if queued >= in.MaxQueued {
			return nil, false, ErrRiskValidationLimit
		}
	}
	var company any
	if companyID > 0 {
		company = companyID
	}
	var suggestion any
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
		suggestion = *in.SuggestionID
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO risk_validation_jobs
    (match_id, cve_id, asset_ref_id, company_id, suggestion_id, template_id,
     requested_by, idempotency_key, status, deadline_at, deadline_window_seconds)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'queued',$9,
        CASE WHEN $9::timestamptz IS NULL THEN NULL
             ELSE GREATEST(1, ROUND(EXTRACT(EPOCH FROM ($9::timestamptz - now())))::int) END)
RETURNING id`, in.MatchID, cveID, assetRefID, company, suggestion, in.TemplateID,
		in.RequestedBy, in.IdempotencyKey, in.Deadline).Scan(&id)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	job, err := s.GetRiskValidationJob(ctx, id)
	if err != nil {
		return nil, false, err
	}
	return job, true, nil
}

func (s *RiskCalendarStore) ClaimRiskValidationJobs(ctx context.Context, limit int) ([]*RiskValidationJob, error) {
	if limit <= 0 {
		return []*RiskValidationJob{}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
WITH picked AS (
    SELECT id
    FROM risk_validation_jobs
    WHERE status = 'queued'
      AND (deadline_at IS NULL OR created_at > now() - interval '24 hours')
    ORDER BY id
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
UPDATE risk_validation_jobs v
SET status = 'running', started_at = COALESCE(v.started_at, now()),
    deadline_at = CASE WHEN v.deadline_at IS NULL THEN NULL
                       ELSE now() + make_interval(secs => COALESCE(v.deadline_window_seconds, 1800)) END
FROM picked
WHERE v.id = picked.id
RETURNING v.id`, limit)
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
	out := make([]*RiskValidationJob, 0, len(ids))
	for _, id := range ids {
		job, err := s.GetRiskValidationJob(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, nil
}

// ClaimRiskValidationJobsByGroup claims queued validations in asset-sized
// batches: at most maxGroups (company_id, asset_ref_id) groups, with at most
// maxPerGroup validation rows per group. Rows in one group share a single scan
// job so a batch of CVEs against one asset does not fan out into one job per
// CVE. A group that already has a running validation or one bound to a scan
// job is skipped so batches for the same asset run one at a time.
func (s *RiskCalendarStore) ClaimRiskValidationJobsByGroup(ctx context.Context, maxGroups, maxPerGroup int) ([]*RiskValidationJob, error) {
	if maxGroups <= 0 {
		return []*RiskValidationJob{}, nil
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
    FROM risk_validation_jobs v
    WHERE v.status = 'queued'
      AND (v.deadline_at IS NULL OR v.created_at > now() - interval '24 hours')
      AND NOT EXISTS (
          SELECT 1 FROM risk_validation_jobs active
          WHERE active.asset_ref_id = v.asset_ref_id
            AND COALESCE(active.company_id, 0) = COALESCE(v.company_id, 0)
            AND active.status IN ('queued', 'running')
            AND (active.status = 'running' OR active.scan_job_id IS NOT NULL)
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
UPDATE risk_validation_jobs v
SET status = 'running', started_at = COALESCE(v.started_at, now()),
    deadline_at = CASE WHEN v.deadline_at IS NULL THEN NULL
                       ELSE now() + make_interval(secs => COALESCE(v.deadline_window_seconds, 1800)) END
FROM picked
WHERE v.id = picked.id
RETURNING v.id`, maxGroups, maxPerGroup)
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
	out := make([]*RiskValidationJob, 0, len(ids))
	for _, id := range ids {
		job, err := s.GetRiskValidationJob(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, nil
}

func (s *RiskCalendarStore) AttachScanJobToRiskValidation(ctx context.Context, id, scanJobID, profileID int64) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET scan_job_id = $1, scan_profile_id = NULLIF($2, 0)
WHERE id = $3 AND status IN ('queued', 'running')`, scanJobID, profileID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrRiskValidationState
	}
	return nil
}

func (s *RiskCalendarStore) AttachScanJobToRiskValidations(ctx context.Context, ids []int64, scanJobID, profileID int64) error {
	if len(ids) == 0 {
		return nil
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET scan_job_id = $1, scan_profile_id = NULLIF($2, 0)
WHERE id = ANY($3::bigint[]) AND status IN ('queued', 'running')`, scanJobID, profileID, int64Array(ids))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); int(n) != len(ids) {
		return ErrRiskValidationState
	}
	return nil
}

func (s *RiskCalendarStore) CancelRiskValidationJob(ctx context.Context, id int64) (*RiskValidationJob, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET status = 'cancelled', error_code = 'cancelled_by_user', error = 'cancelled by operator',
    finished_at = now()
WHERE id = $1 AND status IN ('queued', 'running')`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, lookupErr := s.GetRiskValidationJob(ctx, id); errors.Is(lookupErr, ErrRiskValidationNotFound) {
			return nil, lookupErr
		}
		return nil, ErrRiskValidationState
	}
	return s.GetRiskValidationJob(ctx, id)
}

func (s *RiskCalendarStore) CompleteRiskValidationJob(ctx context.Context, id int64, result, level, note string) (*RiskValidationJob, error) {
	if result != "confirmed" && result != "not_reproduced" && result != "inconclusive" {
		return nil, ErrRiskReviewInvalidInput
	}
	if (result == "confirmed") != (level == "exploited") {
		return nil, ErrRiskReviewInvalidInput
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET status = 'completed', result = $1, confirmation_level = $2,
    conclusion_note = $3, finished_at = now()
WHERE id = $4 AND status = 'running'`, result, level, riskTruncateRunes(strings.TrimSpace(note), 1000), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrRiskValidationState
	}
	return s.GetRiskValidationJob(ctx, id)
}

func (s *RiskCalendarStore) FailRiskValidationJob(ctx context.Context, id int64, errorCode, message string) error {
	if strings.TrimSpace(errorCode) == "" {
		errorCode = "job_failed"
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET status = 'failed', error_code = $1, error = $2, finished_at = now()
WHERE id = $3 AND status IN ('queued', 'running')`,
		errorCode, riskTruncateRunes(strings.TrimSpace(message), 1000), id)
	return err
}

func (s *RiskCalendarStore) ExpireRiskValidationJobs(ctx context.Context) ([]RiskValidationScanRef, error) {
	rows, err := s.db.QueryContext(ctx, `
UPDATE risk_validation_jobs
SET status = 'failed', error_code = 'deadline_exceeded', error = 'validation job deadline exceeded',
    finished_at = now()
WHERE (status = 'running' AND deadline_at IS NOT NULL AND deadline_at < now())
   OR (status = 'queued' AND deadline_at IS NOT NULL AND created_at < now() - interval '24 hours')
RETURNING id, COALESCE(scan_job_id, 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskValidationScanRef{}
	for rows.Next() {
		var ref RiskValidationScanRef
		if err := rows.Scan(&ref.ValidationID, &ref.ScanJobID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// ListRiskValidationScanStates returns running validations whose scan job has
// reached a terminal status. The scan-plane job remains authoritative.
func (s *RiskCalendarStore) ListRiskValidationScanStates(ctx context.Context) ([]RiskValidationScanState, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT v.id, v.scan_job_id, j.status, COALESCE(j.error, ''),
       (SELECT COUNT(*) FROM scan_work_items w
        WHERE w.job_id = j.id AND w.state IN ('failed', 'expired')),
       COALESCE((SELECT string_agg(w.error, ' ' ORDER BY w.id)
                 FROM scan_work_items w
                 WHERE w.job_id = j.id AND w.state IN ('failed', 'expired')), '')
FROM risk_validation_jobs v
JOIN scan_jobs j ON j.id = v.scan_job_id
WHERE v.status = 'running'
  AND j.status IN ('completed', 'partial', 'failed', 'cancelled')
ORDER BY v.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskValidationScanState{}
	for rows.Next() {
		var item RiskValidationScanState
		if err := rows.Scan(&item.ValidationID, &item.ScanJobID, &item.ScanStatus,
			&item.ScanError, &item.FailedWorkItems, &item.FailedWorkError); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *RiskCalendarStore) GetRiskValidationScanState(ctx context.Context, id int64) (*RiskValidationScanState, error) {
	var item RiskValidationScanState
	err := s.db.QueryRowContext(ctx, `
SELECT v.id, v.scan_job_id, j.status, COALESCE(j.error, ''),
       (SELECT COUNT(*) FROM scan_work_items w
        WHERE w.job_id = j.id AND w.state IN ('failed', 'expired')),
       COALESCE((SELECT string_agg(w.error, ' ' ORDER BY w.id)
                 FROM scan_work_items w
                 WHERE w.job_id = j.id AND w.state IN ('failed', 'expired')), '')
FROM risk_validation_jobs v
JOIN scan_jobs j ON j.id = v.scan_job_id
WHERE v.id = $1`, id).Scan(&item.ValidationID, &item.ScanJobID, &item.ScanStatus,
		&item.ScanError, &item.FailedWorkItems, &item.FailedWorkError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskValidationNotFound
	}
	return &item, err
}

// HasRiskValidationCandidate checks whether the scan job produced a nuclei
// candidate for the requested CVE on the matched host. It returns the canonical
// candidate id used by the evidence reference when one exists.
func (s *RiskCalendarStore) HasRiskValidationCandidate(ctx context.Context, scanJobID int64, cveID string, hosts []string) (int64, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, asset_key, COALESCE(data->>'host', '')
FROM scan_candidates
WHERE job_id = $1 AND lower(template_id) = lower($2)
ORDER BY id`, scanJobID, strings.TrimSpace(cveID))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	wanted := map[string]bool{}
	for _, host := range hosts {
		if normalized := riskValidationHost(host); normalized != "" {
			wanted[normalized] = true
		}
	}
	for rows.Next() {
		var id int64
		var assetKey, dataHost string
		if err := rows.Scan(&id, &assetKey, &dataHost); err != nil {
			return 0, err
		}
		if wanted[riskValidationHost(assetKey)] || wanted[riskValidationHost(dataHost)] {
			return id, nil
		}
	}
	return 0, rows.Err()
}

func riskValidationHost(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if parsed, err := url.Parse(raw); err == nil {
			raw = parsed.Hostname()
		}
	}
	raw = strings.Trim(raw, "[]")
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	return strings.TrimSuffix(strings.TrimSpace(raw), ".")
}

func riskValidationResultTarget(job *RiskValidationJob) (evidence, exploit string) {
	evidence, exploit = "fingerprint_matched", "not_tested"
	switch job.Result {
	case "confirmed":
		evidence, exploit = "confirmed_exploited", "verified"
	case "not_reproduced":
		exploit = "failed"
	case "inconclusive":
		exploit = "inconclusive"
	}
	return evidence, exploit
}

// ApplyRiskValidationJobEvidence writes the deterministic POC conclusion back
// to the risk axes. It is monotonic and idempotent and never changes triage.
func (s *RiskCalendarStore) ApplyRiskValidationJobEvidence(ctx context.Context, validationJobID int64) (*RiskIntelQueueItem, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var matchID, assetRefID, suggestionID, scanJobID int64
	var result, level, status, cveID string
	err = tx.QueryRowContext(ctx, `
SELECT match_id, asset_ref_id, COALESCE(suggestion_id, 0), COALESCE(scan_job_id, 0),
       result, confirmation_level, status, cve_id
FROM risk_validation_jobs WHERE id = $1 FOR UPDATE`, validationJobID).
		Scan(&matchID, &assetRefID, &suggestionID, &scanJobID, &result, &level, &status, &cveID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRiskValidationNotFound
	}
	if err != nil {
		return nil, false, err
	}
	if status != "completed" || result == "" || scanJobID <= 0 {
		return nil, false, fmt.Errorf("%w: validation is not completed with evidence", ErrRiskValidationState)
	}
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return nil, false, err
	}
	targetEvidence := current.Evidence
	targetExploit := current.Exploitability
	refKind, refID := "scan_job", scanJobID
	reason := fmt.Sprintf("risk POC validation: %s/%s (%s)", result, level, cveID)
	switch result {
	case "confirmed":
		targetEvidence = "confirmed_exploited"
		targetExploit = "verified"
		var candidateID int64
		err := tx.QueryRowContext(ctx, `
SELECT c.id
FROM scan_candidates c
WHERE c.job_id = $1 AND lower(c.template_id) = lower($2)
ORDER BY c.id LIMIT 1`, scanJobID, cveID).Scan(&candidateID)
		if err == nil {
			refKind, refID = "scan_candidate", candidateID
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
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
	res, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches
SET evidence_level = $1, exploitability_state = $2, revision = revision + 1
WHERE id = $3 AND revision = $4`, targetEvidence, targetExploit, matchID, current.Revision)
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, false, ErrRiskRevisionConflict
	}
	var suggestion any
	if suggestionID > 0 {
		suggestion = suggestionID
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_match_events
    (match_id, cve_id, asset_ref_id, event_kind, from_evidence_level, to_evidence_level,
     from_exploitability_state, to_exploitability_state, reference_kind, reference_id,
     reason, actor_user_id, actor_kind, task_id, suggestion_id)
VALUES ($1,$2,$3,'evidence',$4,$5,$6,$7,$8,$9,$10,NULL,'system',NULL,$11)`,
		matchID, current.CVEID, current.AssetRefID, current.Evidence, targetEvidence,
		current.Exploitability, targetExploit, refKind, refID, reason, suggestion); err != nil {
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

func (s *RiskCalendarStore) CountRunningRiskValidationJobs(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(DISTINCT scan_job_id) + COUNT(*) FILTER (WHERE scan_job_id IS NULL)
FROM risk_validation_jobs
WHERE status = 'running'`).Scan(&count)
	return count, err
}

// CountActiveRiskValidationJobsForScanJob reports how many queued/running
// validation rows still depend on a shared scan job.
func (s *RiskCalendarStore) CountActiveRiskValidationJobsForScanJob(ctx context.Context, scanJobID int64) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_validation_jobs
WHERE scan_job_id = $1 AND status IN ('queued', 'running')`, scanJobID).Scan(&count)
	return count, err
}

func (s *RiskCalendarStore) CountQueuedRiskValidationJobs(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM risk_validation_jobs WHERE status = 'queued'`).Scan(&count)
	return count, err
}

func (s *RiskCalendarStore) RequeueOrphanedRiskValidationJobs(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE risk_validation_jobs
SET status = 'queued', started_at = NULL
WHERE status = 'running' AND scan_job_id IS NULL
  AND started_at IS NOT NULL AND started_at < now() - interval '1 minute'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// attachRiskVerificationStates decorates a queue page with the in-flight
// verification state per match. When both a read-only request and a POC job are
// active the running one wins, otherwise the most recent kind is kept.
func (s *RiskCalendarStore) attachRiskVerificationStates(ctx context.Context, items []RiskIntelQueueItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	index := make(map[int64]int, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
		index[items[i].ID] = i
	}
	apply := func(kind string, rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var matchID int64
			var status string
			if err := rows.Scan(&matchID, &status); err != nil {
				return err
			}
			position, ok := index[matchID]
			if !ok {
				continue
			}
			current := &items[position]
			if current.VerificationStatus == "running" && status != "running" {
				continue
			}
			current.VerificationKind = kind
			current.VerificationStatus = status
		}
		return rows.Err()
	}
	readRows, err := s.db.QueryContext(ctx, `
SELECT match_id, status
FROM risk_verification_requests
WHERE match_id = ANY($1::bigint[]) AND status IN ('queued', 'running')
ORDER BY match_id, CASE status WHEN 'running' THEN 0 ELSE 1 END, id DESC`, int64Array(ids))
	if err != nil {
		return err
	}
	if err := apply("read_only", readRows); err != nil {
		return err
	}
	pocRows, err := s.db.QueryContext(ctx, `
SELECT match_id, status
FROM risk_validation_jobs
WHERE match_id = ANY($1::bigint[]) AND status IN ('queued', 'running')
ORDER BY match_id, CASE status WHEN 'running' THEN 0 ELSE 1 END, id DESC`, int64Array(ids))
	if err != nil {
		return err
	}
	return apply("poc", pocRows)
}
