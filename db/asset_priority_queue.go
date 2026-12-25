package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const assetScoreRecomputeMaxAttempts = 5

const assetPriorityConfidenceBackfillFlag = "confidence_v2_backfill"

// EnqueueAssetPriorityModelBackfill queues external assets that do not yet
// have a current-model score row. It runs at worker startup, so deploying a
// new scoring model upgrades existing assets without waiting for an operator
// to press refresh. Already-current assets conflict on asset_id and are left
// untouched.
func (s *AssetStore) EnqueueAssetPriorityModelBackfill(modelVersion string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("asset store is unavailable")
	}
	modelVersion = strings.TrimSpace(modelVersion)
	if modelVersion == "" {
		return 0, fmt.Errorf("model version is required")
	}
	res, err := s.db.Exec(`
INSERT INTO asset_score_recompute_queue(asset_id, reasons)
SELECT ar.local_id, ARRAY['model_version_backfill']
FROM asset_refs ar
WHERE ar.plane = 'external'
  AND ar.local_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM asset_entry_scores es
      WHERE es.asset_ref_id = ar.id AND es.model_version = $1
  )
ON CONFLICT (asset_id) DO NOTHING`, modelVersion)
	if err != nil {
		return 0, err
	}
	count, _ := res.RowsAffected()
	return count, nil
}

// EnqueueAllAssetPriorityRecompute forces a recompute for every external
// asset. Model activation uses it because switching the shadow comparator (or
// re-activating an existing version) must regenerate live and shadow rows even
// when the active model_version value itself did not change.
func (s *AssetStore) EnqueueAllAssetPriorityRecompute(reason string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("asset store is unavailable")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "model_activation"
	}
	res, err := s.db.Exec(`
INSERT INTO asset_score_recompute_queue(asset_id, reasons, first_dirty_at, last_dirty_at, available_at)
SELECT ar.local_id, ARRAY[$1::text], now(), now(), now()
FROM asset_refs ar
WHERE ar.plane='external' AND ar.local_id IS NOT NULL
ON CONFLICT (asset_id) DO UPDATE SET
    reasons = CASE
        WHEN $1::text = ANY(asset_score_recompute_queue.reasons)
            THEN asset_score_recompute_queue.reasons
        ELSE array_append(asset_score_recompute_queue.reasons, $1::text)
    END,
    first_dirty_at = now(),
    last_dirty_at = now(),
    available_at = now(),
    claimed_at = NULL,
    claimed_by = '',
    attempts = 0,
    last_error = ''`, reason)
	if err != nil {
		return 0, err
	}
	count, _ := res.RowsAffected()
	return count, nil
}

// EnqueueAssetPriorityConfidenceBackfill refreshes every existing external
// score row once after the confidence formula changes. The schema flag makes
// the upgrade idempotent: restarts leave this queue untouched. Already-queued
// assets keep their reasons and are made available immediately.
func (s *AssetStore) EnqueueAssetPriorityConfidenceBackfill() (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("asset store is unavailable")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`
INSERT INTO asset_priority_schema_flags(flag) VALUES ($1)
ON CONFLICT (flag) DO NOTHING`, assetPriorityConfidenceBackfillFlag)
	if err != nil {
		return 0, err
	}
	if applied, _ := res.RowsAffected(); applied == 0 {
		return 0, nil
	}
	res, err = tx.Exec(`
INSERT INTO asset_score_recompute_queue(asset_id, reasons, first_dirty_at, last_dirty_at, available_at)
SELECT ar.local_id, ARRAY['confidence_backfill'], now(), now(), now()
FROM asset_refs ar
WHERE ar.plane='external' AND ar.local_id IS NOT NULL
ON CONFLICT (asset_id) DO UPDATE SET
    reasons = CASE
        WHEN 'confidence_backfill' = ANY(asset_score_recompute_queue.reasons)
            THEN asset_score_recompute_queue.reasons
        ELSE array_append(asset_score_recompute_queue.reasons, 'confidence_backfill')
    END,
    first_dirty_at = now(),
    last_dirty_at = now(),
    available_at = now(),
    claimed_at = NULL,
    claimed_by = '',
    attempts = 0,
    last_error = ''`)
	if err != nil {
		return 0, err
	}
	count, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

// AssetScoreRecomputeJob is one claimed asset waiting for its derived entry
// scores to be recalculated from stored evidence.
type AssetScoreRecomputeJob struct {
	AssetID     int64     `json:"asset_id"`
	Attempts    int       `json:"attempts"`
	Reasons     []string  `json:"reasons"`
	LastDirtyAt time.Time `json:"last_dirty_at"`
}

// ClaimAssetScoreRecomputeJobs leases ready queue rows to one worker. The
// claim increments attempts and marks existing external snapshots as
// recompute_pending while their numeric values remain readable.
func (s *AssetStore) ClaimAssetScoreRecomputeJobs(workerID string, limit int, lease time.Duration) ([]AssetScoreRecomputeJob, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	rows, err := s.db.Query(`
WITH claimed AS (
    SELECT asset_id
    FROM asset_score_recompute_queue
    WHERE available_at <= now()
      AND (claimed_at IS NULL OR claimed_at < now() - make_interval(secs => $3))
    ORDER BY last_dirty_at, asset_id
    LIMIT $2
    FOR UPDATE SKIP LOCKED
)
UPDATE asset_score_recompute_queue q
SET claimed_at = now(), claimed_by = $1, attempts = q.attempts + 1
FROM claimed
WHERE q.asset_id = claimed.asset_id
RETURNING q.asset_id, q.attempts, COALESCE(array_to_json(q.reasons)::text, '[]'), q.last_dirty_at`,
		workerID, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]AssetScoreRecomputeJob, 0)
	for rows.Next() {
		var job AssetScoreRecomputeJob
		var reasonsRaw []byte
		if err := rows.Scan(&job.AssetID, &job.Attempts, &reasonsRaw, &job.LastDirtyAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(reasonsRaw, &job.Reasons)
		if job.Reasons == nil {
			job.Reasons = []string{}
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return jobs, nil
	}
	ids := make([]int64, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.AssetID)
	}
	if _, err := s.db.Exec(`
UPDATE asset_entry_scores es
SET score_status = 'recompute_pending'
FROM asset_refs ar
WHERE ar.id = es.asset_ref_id
  AND ar.plane = 'external'
  AND ar.local_id = ANY($1::bigint[])
  AND es.score_status <> 'error'`, ids); err != nil {
		return nil, fmt.Errorf("mark recompute pending: %w", err)
	}
	return jobs, nil
}

// CompleteAssetScoreRecomputeJob removes a finished queue row. If evidence
// changed again after the claim, the row is released for another pass instead
// of being deleted, so those newer changes are never dropped.
func (s *AssetStore) CompleteAssetScoreRecomputeJob(assetID int64, workerID string) (bool, error) {
	if s == nil || s.db == nil {
		return false, fmt.Errorf("asset store is unavailable")
	}
	var deleted int64
	err := s.db.QueryRow(`
DELETE FROM asset_score_recompute_queue
WHERE asset_id = $1 AND claimed_by = $2 AND last_dirty_at <= claimed_at
RETURNING asset_id`, assetID, workerID).Scan(&deleted)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if _, err := s.db.Exec(`
UPDATE asset_score_recompute_queue
SET claimed_at = NULL, claimed_by = '', available_at = now(), last_error = ''
WHERE asset_id = $1 AND claimed_by = $2 AND last_dirty_at > claimed_at`, assetID, workerID); err != nil {
		return false, err
	}
	return false, nil
}

// FailAssetScoreRecomputeJob schedules a retry with exponential backoff. Once
// the attempt budget is exhausted, existing snapshots are marked error and the
// queue row is dropped; a new evidence event will enqueue the asset again.
func (s *AssetStore) FailAssetScoreRecomputeJob(assetID int64, workerID, errText string) (bool, error) {
	if s == nil || s.db == nil {
		return false, fmt.Errorf("asset store is unavailable")
	}
	if len(errText) > 1000 {
		errText = errText[:1000]
	}
	var attempts int
	err := s.db.QueryRow(`
SELECT attempts FROM asset_score_recompute_queue
WHERE asset_id = $1 AND claimed_by = $2`, assetID, workerID).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if attempts >= assetScoreRecomputeMaxAttempts {
		tx, err := s.db.Begin()
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`
UPDATE asset_entry_scores es
SET score_status = 'error'
FROM asset_refs ar
WHERE ar.id = es.asset_ref_id
  AND ar.plane = 'external'
  AND ar.local_id = $1`, assetID); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id = $1 AND claimed_by = $2`, assetID, workerID); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return true, nil
	}
	backoffSeconds := 15 * (1 << (attempts - 1))
	if backoffSeconds > 30*60 {
		backoffSeconds = 30 * 60
	}
	_, err = s.db.Exec(`
UPDATE asset_score_recompute_queue
SET claimed_at = NULL,
    claimed_by = '',
    last_error = $3,
    available_at = now() + make_interval(secs => $4)
WHERE asset_id = $1 AND claimed_by = $2`, assetID, workerID, errText, backoffSeconds)
	return false, err
}

// AssetScoreRecomputeQueueSize reports queued rows, used by operations and
// tests to confirm evidence mutations are being picked up.
func (s *AssetStore) AssetScoreRecomputeQueueSize() (int, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("asset store is unavailable")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM asset_score_recompute_queue`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}
