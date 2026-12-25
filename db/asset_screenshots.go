package db

import (
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// ErrScreenshotProfileUnavailable means the seeded screenshot workflow is
// missing or disabled.
var ErrScreenshotProfileUnavailable = errors.New("http-screenshot profile is unavailable")

// ScreenshotCandidate is one HTTP service asset that still needs a screenshot.
type ScreenshotCandidate struct {
	AssetID     int64
	CompanyID   int64
	CompanyName string
	URL         string
}

// ScreenshotProfileID returns the newest enabled screenshot profile.
func (s *ScanStore) ScreenshotProfileID() (int64, error) {
	var id int64
	err := s.db.QueryRow(`
SELECT id
FROM scan_profiles
WHERE name='http-screenshot' AND enabled
ORDER BY version DESC, id DESC
LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrScreenshotProfileUnavailable
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// HasActiveScreenshotJob reports whether a screenshot job is still queued or
// running. A paused job is intentionally not treated as active: otherwise one
// operator-paused batch would stop automatic screenshot collection forever.
// ClaimScreenshotCandidates still excludes URLs inside paused jobs, so the
// collector never creates a duplicate capture for them.
func (s *ScanStore) HasActiveScreenshotJob() (bool, error) {
	var active bool
	err := s.db.QueryRow(`
SELECT EXISTS(
    SELECT 1
    FROM scan_jobs j
    JOIN scan_profiles p ON p.id=j.profile_id
    WHERE p.name='http-screenshot'
      AND j.status IN ('queued','running')
)`).Scan(&active)
	return active, err
}

// StaleScreenshotJobs lists automatic screenshot jobs that have been queued or
// running for too long. A node restart can leave the job's work items without a
// live lease; without this guard HasActiveScreenshotJob would block every later
// batch forever.
func (s *ScanStore) StaleScreenshotJobs(olderThan time.Duration) ([]int64, error) {
	if olderThan <= 0 {
		olderThan = time.Hour
	}
	rows, err := s.db.Query(`
SELECT j.id
FROM scan_jobs j
JOIN scan_profiles p ON p.id=j.profile_id
WHERE p.name='http-screenshot'
  AND j.status IN ('queued','running')
  AND COALESCE(j.started_at, j.created_at) < now() - ($1::int * interval '1 second')
ORDER BY j.id`, int(olderThan/time.Second))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// LinkHTTPScreenshotSiblings reuses the captured HTTPS screenshot for the
// equivalent HTTP asset on the same host. httpx follows the redirect and keys
// the screenshot by the final URL, which would otherwise leave the 80/443
// duplicate forever in the "missing screenshot" queue.
func (s *ScanStore) LinkHTTPScreenshotSiblings() (int64, error) {
	res, err := s.db.Exec(`
UPDATE assets a
SET screenshot_artifact_id=s.screenshot_artifact_id,
    screenshot_attempts=0,
    screenshot_skip_reason=''
FROM assets s
WHERE a.type='service'
  AND a.screenshot_artifact_id IS NULL
  AND a.url LIKE 'http://%'
  AND (a.port IS NULL OR a.port=80)
  AND s.type='service'
  AND s.url LIKE 'https://%'
  AND (s.port IS NULL OR s.port=443)
  AND s.url ~ '^https://[^/]+/?$'
  AND a.url ~ '^http://[^/]+/?$'
  AND s.screenshot_artifact_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM scan_artifacts sa WHERE sa.id=s.screenshot_artifact_id AND sa.size_bytes > 0)
  AND a.company_id IS NOT DISTINCT FROM s.company_id
  AND a.domain = s.domain`)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

// LinkRedirectScreenshotSiblings reuses a www page screenshot for its apex
// redirect asset. Jobs such as example.com -> www.example.com render only the
// destination; without this the 3xx row stays in the missing queue even though
// the operator sees the page in the sibling row.
func (s *ScanStore) LinkRedirectScreenshotSiblings() (int64, error) {
	res, err := s.db.Exec(`
UPDATE assets a
SET screenshot_artifact_id=s.screenshot_artifact_id,
    screenshot_attempts=0,
    screenshot_skip_reason=''
FROM assets s
WHERE a.type='service'
  AND a.service_type='http'
  AND a.screenshot_artifact_id IS NULL
  AND COALESCE(a.status_code,0) BETWEEN 300 AND 399
  AND COALESCE(a.root_domain,'') <> ''
  AND a.root_domain = s.root_domain
  AND a.company_id IS NOT DISTINCT FROM s.company_id
  AND s.type='service'
  AND s.service_type='http'
  AND s.screenshot_artifact_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM scan_artifacts sa WHERE sa.id=s.screenshot_artifact_id AND sa.size_bytes > 0)
  AND (
      (a.domain = a.root_domain AND s.domain = 'www.' || a.root_domain)
      OR (s.domain = s.root_domain AND a.domain = 'www.' || s.root_domain)
  )`)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ClearInvalidScreenshotRefs drops references to artifacts that no longer
// exist or have no bytes. The assets page then renders "missing" instead of a
// permanently broken image, and the screenshot collector can claim them again.
func (s *ScanStore) ClearInvalidScreenshotRefs() (int64, error) {
	res, err := s.db.Exec(`
UPDATE assets a
SET screenshot_artifact_id=NULL, screenshot_attempted_at=NULL, screenshot_attempts=0,
    screenshot_skip_reason=''
WHERE a.screenshot_artifact_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM scan_artifacts sa
      WHERE sa.id=a.screenshot_artifact_id AND sa.size_bytes > 0
  )`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ScreenshotArtifactAvailable reports whether an asset's screenshot reference
// still points at a readable artifact. The completion drawer uses it so a
// dangling reference is not shown as a completed capture.
func (s *ScanStore) ScreenshotArtifactAvailable(assetID int64) (bool, error) {
	if assetID <= 0 {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRow(`
SELECT EXISTS(
    SELECT 1
    FROM assets a
    JOIN scan_artifacts sa ON sa.id=a.screenshot_artifact_id
    WHERE a.id=$1 AND sa.size_bytes > 0
)`, assetID).Scan(&ok)
	return ok, err
}

// ReleaseScreenshotCandidates makes assets claimable again after a screenshot
// job could not be created or started. Without this, a transient control-plane
// error would suppress retries for the whole retry window.
func (s *ScanStore) ReleaseScreenshotCandidates(assetIDs []int64) error {
	if len(assetIDs) == 0 {
		return nil
	}
	_, err := s.db.Exec(`
UPDATE assets
SET screenshot_attempted_at=NULL,
    screenshot_attempts=GREATEST(screenshot_attempts-1, 0)
WHERE id = ANY($1::bigint[])
  AND screenshot_artifact_id IS NULL`, assetIDs)
	return err
}

// MarkScreenshotSkipped records a terminal quality decision (for example a
// generic 404 error page) so the automatic collector does not keep capturing
// the same non-useful page. A manual screenshot job clears the marker.
func (s *ScanStore) MarkScreenshotSkipped(assetID int64, reason string) error {
	if assetID <= 0 {
		return nil
	}
	return markScreenshotSkipped(s.db, assetID, reason)
}

// MarkScreenshotSkipped is the transaction-aware variant used while result
// ingestion already holds an asset row lock. Opening a second connection here
// would deadlock: the outer transaction cannot commit until this call returns,
// and this call waits for the outer transaction's row lock.
func (s *AssetStore) MarkScreenshotSkipped(assetID int64, reason string) error {
	if assetID <= 0 {
		return nil
	}
	return markScreenshotSkipped(s.execer(), assetID, reason)
}

func markScreenshotSkipped(exec assetExecer, assetID int64, reason string) error {
	_, err := exec.Exec(`
UPDATE assets
SET screenshot_artifact_id=NULL,
    screenshot_attempted_at=now(),
    screenshot_attempts=GREATEST(screenshot_attempts, 3),
    screenshot_skip_reason=$2
WHERE id=$1`, assetID, strings.TrimSpace(reason))
	return err
}

// ResetScreenshotAttempts makes a manual capture a real retry. Automatic
// collectors keep their attempt counters so backoff cannot be bypassed.
func (s *ScanStore) ResetScreenshotAttempts(assetIDs []int64) error {
	if len(assetIDs) == 0 {
		return nil
	}
	_, err := s.db.Exec(`
UPDATE assets
SET screenshot_attempted_at=NULL,
    screenshot_attempts=0,
    screenshot_skip_reason=''
WHERE id = ANY($1::bigint[])`, assetIDs)
	return err
}

// ClaimScreenshotCandidates atomically selects assets missing a screenshot and
// stamps their last attempt. Active screenshot jobs are excluded by scope URL.
// Retryable responses (2xx/3xx) back off two hours, then 24 hours after three
// attempts, and stop after five automatic attempts. Other responses back off
// retryAfter and stop after three attempts, so a refused page cannot churn the
// screenshot queue forever.
func (s *ScanStore) ClaimScreenshotCandidates(limit int, retryAfter time.Duration) ([]ScreenshotCandidate, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if retryAfter <= 0 {
		retryAfter = 6 * time.Hour
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	rows, err := tx.Query(`
WITH candidates AS (
    SELECT a.id
    FROM assets a
    JOIN companies c ON c.id=a.company_id
    WHERE a.type='service'
      AND a.url IS NOT NULL AND a.url <> ''
      AND a.company_id IS NOT NULL
      AND (
          a.screenshot_artifact_id IS NULL
          OR NOT EXISTS (
              SELECT 1 FROM scan_artifacts sa
              WHERE sa.id=a.screenshot_artifact_id AND sa.size_bytes > 0
          )
      )
      AND COALESCE(a.status_code,0) <> 204
      AND COALESCE(a.screenshot_skip_reason,'') = ''
      AND CASE
          WHEN COALESCE(a.status_code,0) BETWEEN 200 AND 399
              THEN a.screenshot_attempts < 5
          ELSE a.screenshot_attempts < 3
      END
      AND (
          a.screenshot_attempts = 0
          OR a.screenshot_attempted_at IS NULL
          OR a.screenshot_attempted_at < now() - CASE
              WHEN COALESCE(a.status_code,0) BETWEEN 200 AND 399
                  THEN CASE WHEN a.screenshot_attempts >= 3
                            THEN interval '24 hours'
                            ELSE interval '2 hours' END
              ELSE ($2::int * interval '1 second')
          END
      )
      AND NOT EXISTS (
          SELECT 1
          FROM scan_jobs j
          WHERE j.status IN ('queued','running','paused')
            AND j.scope_snapshot->'urls' ? a.url
      )
    ORDER BY (COALESCE(a.status_code,0) BETWEEN 200 AND 399) DESC,
             a.last_seen DESC NULLS LAST,
             a.id
    LIMIT $1
    FOR UPDATE OF a SKIP LOCKED
), claimed AS (
    UPDATE assets a
    SET screenshot_attempted_at=now(),
        screenshot_attempts=a.screenshot_attempts+1
    FROM candidates c
    WHERE a.id=c.id
    RETURNING a.id, a.company_id, a.url
)
SELECT a.id, a.company_id, c.name, a.url
FROM assets a
JOIN companies c ON c.id=a.company_id
JOIN claimed ON claimed.id=a.id
ORDER BY a.company_id, a.id`, limit, int(retryAfter/time.Second))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScreenshotCandidate
	for rows.Next() {
		var item ScreenshotCandidate
		if err := rows.Scan(&item.AssetID, &item.CompanyID, &item.CompanyName, &item.URL); err != nil {
			return nil, err
		}
		item.URL = strings.TrimSpace(item.URL)
		if item.URL != "" {
			out = append(out, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CompanyID != out[j].CompanyID {
			return out[i].CompanyID < out[j].CompanyID
		}
		return out[i].AssetID < out[j].AssetID
	})
	return out, nil
}
