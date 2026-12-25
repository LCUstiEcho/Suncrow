package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrAssetRefreshProfileUnavailable means the seeded asset-refresh profile is
// missing or disabled.
var ErrAssetRefreshProfileUnavailable = errors.New("asset-refresh profile is unavailable")

// ProbeCandidate is one HTTP service that still needs a status or favicon.
type ProbeCandidate struct {
	AssetID     int64
	CompanyID   int64
	CompanyName string
	URL         string
}

// AssetRefreshProfileID returns the newest enabled asset-refresh profile.
func (s *ScanStore) AssetRefreshProfileID() (int64, error) {
	var id int64
	err := s.db.QueryRow(`
SELECT id
FROM scan_profiles
WHERE name='asset-refresh' AND enabled
ORDER BY version DESC, id DESC
LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrAssetRefreshProfileUnavailable
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// ClaimProbeCandidates selects library HTTP assets that still lack a status
// code or a favicon. The scan-node profile combines both probes in one httpx
// run, so task-less FOFA assets no longer sit permanently without HTTP
// metadata. Favicons are only retried for 2xx/3xx responses: error pages and
// JSON APIs have no icon to fetch. Each asset gets at most three automatic
// attempts (six hours apart, then 24 hours), after which it is left alone.
func (s *ScanStore) ClaimProbeCandidates(limit int, retryAfter time.Duration) ([]ProbeCandidate, error) {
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
    WHERE a.type IN ('app','service','endpoint')
      AND COALESCE(a.url,'') ~* '^https?://'
      AND a.company_id IS NOT NULL
      AND COALESCE(a.quality,'ok') = 'ok'
      AND (
          (a.status_code IS NULL AND cardinality(COALESCE(a.task_ids,'{}')) = 0)
          OR (
              COALESCE(a.favicon_mmh3,'') = ''
              AND a.status_code BETWEEN 200 AND 399
          )
      )
      AND a.probe_attempts < 3
      AND (
          a.probe_attempted_at IS NULL
          OR a.probe_attempted_at < now() - CASE
              WHEN a.probe_attempts >= 2 THEN interval '24 hours'
              ELSE ($2::int * interval '1 second')
          END
      )
      AND NOT EXISTS (
          SELECT 1
          FROM scan_jobs j
          JOIN scan_profiles p ON p.id=j.profile_id
          WHERE p.name='asset-refresh'
            AND j.status IN ('queued','running','paused')
            AND j.scope_snapshot->'urls' ? a.url
      )
    ORDER BY (a.status_code IS NULL) DESC, a.last_seen DESC NULLS LAST, a.id
    LIMIT $1
    FOR UPDATE OF a SKIP LOCKED
), claimed AS (
    UPDATE assets a
    SET probe_attempted_at=now(),
        probe_attempts=a.probe_attempts+1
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
	var out []ProbeCandidate
	for rows.Next() {
		var item ProbeCandidate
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
	return out, nil
}

// ReleaseProbeCandidates rolls back a claim after a job could not be created
// or started.
func (s *ScanStore) ReleaseProbeCandidates(assetIDs []int64) error {
	if len(assetIDs) == 0 {
		return nil
	}
	_, err := s.db.Exec(`
UPDATE assets
SET probe_attempted_at=CASE WHEN probe_attempts <= 1 THEN NULL ELSE now() END,
    probe_attempts=GREATEST(probe_attempts-1, 0)
WHERE id = ANY($1::bigint[])`, assetIDs)
	return err
}
