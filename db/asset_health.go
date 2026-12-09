package db

import "context"

// AssetHealth is the operational snapshot shown on the asset overview tab.
// Counts are company-scoped; artifact storage and stale-job numbers are global
// because the scan plane is shared.
type AssetHealth struct {
	HTTPTotal             int64 `json:"http_total"`
	StatusCovered         int64 `json:"status_covered"`
	TitleCovered          int64 `json:"title_covered"`
	FaviconCovered        int64 `json:"favicon_covered"`
	ScreenshotCovered     int64 `json:"screenshot_covered"`
	ScreenshotPending     int64 `json:"screenshot_pending"`
	ScreenshotSkipped     int64 `json:"screenshot_skipped"`
	ProbePending          int64 `json:"probe_pending"`
	ProbeBackoff          int64 `json:"probe_backoff"`
	InvalidScreenshotRefs int64 `json:"invalid_screenshot_refs"`
	StaleScreenshotJobs   int64 `json:"stale_screenshot_jobs"`
	ScreenshotArtifacts   int64 `json:"screenshot_artifacts"`
	ScreenshotZeroBytes   int64 `json:"screenshot_zero_bytes"`
	ScreenshotBytes       int64 `json:"screenshot_bytes"`
}

// Health aggregates asset completeness and queue health.
func (s *AssetStore) Health(ctx context.Context, companyID int64, unassigned bool) (*AssetHealth, error) {
	out := &AssetHealth{}
	err := s.db.QueryRowContext(ctx, `
WITH scoped AS (
    SELECT *
    FROM assets
    WHERE COALESCE(quality,'ok')='ok'
      AND ($1::bigint = 0 OR company_id = $1)
      AND (NOT $2::boolean OR company_id IS NULL)
)
SELECT
    count(*) FILTER (WHERE type='service' AND service_type='http'),
    count(*) FILTER (WHERE type='service' AND service_type='http' AND status_code IS NOT NULL),
    count(*) FILTER (WHERE type='service' AND service_type='http' AND COALESCE(page_title,'')<>''),
    count(*) FILTER (WHERE type='service' AND service_type='http' AND COALESCE(favicon_mmh3,'')<>''),
    count(*) FILTER (WHERE type='service' AND service_type='http' AND screenshot_artifact_id IS NOT NULL),
    count(*) FILTER (WHERE type='service' AND service_type='http'
        AND screenshot_artifact_id IS NULL
        AND COALESCE(screenshot_skip_reason,'')=''
        AND COALESCE(status_code,0)<>204
        AND NOT (screenshot_attempts>=3 AND COALESCE(status_code,0) NOT BETWEEN 200 AND 299)),
    count(*) FILTER (WHERE type='service' AND service_type='http'
        AND (COALESCE(screenshot_skip_reason,'')<>''
             OR (screenshot_attempts>=3 AND COALESCE(status_code,0) NOT BETWEEN 200 AND 299))),
    count(*) FILTER (WHERE type IN ('app','service','endpoint')
        AND COALESCE(url,'') ~* '^https?://'
        AND (
            (status_code IS NULL AND cardinality(COALESCE(task_ids,'{}'))=0)
            OR (COALESCE(favicon_mmh3,'')='' AND (cardinality(COALESCE(task_ids,'{}'))=0 OR status_code IS NOT NULL))
        )),
    count(*) FILTER (WHERE type IN ('app','service','endpoint')
        AND COALESCE(url,'') ~* '^https?://'
        AND probe_attempts >= 3
        AND (
            (status_code IS NULL AND cardinality(COALESCE(task_ids,'{}'))=0)
            OR (COALESCE(favicon_mmh3,'')='' AND (cardinality(COALESCE(task_ids,'{}'))=0 OR status_code IS NOT NULL))
        )),
    count(*) FILTER (WHERE screenshot_artifact_id IS NOT NULL
        AND NOT EXISTS (
            SELECT 1 FROM scan_artifacts sa
            WHERE sa.id=scoped.screenshot_artifact_id AND sa.size_bytes>0
        ))
FROM scoped`, companyID, unassigned).Scan(
		&out.HTTPTotal, &out.StatusCovered, &out.TitleCovered, &out.FaviconCovered,
		&out.ScreenshotCovered, &out.ScreenshotPending, &out.ScreenshotSkipped,
		&out.ProbePending, &out.ProbeBackoff, &out.InvalidScreenshotRefs,
	)
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT count(*), COALESCE(sum(size_bytes),0), count(*) FILTER (WHERE size_bytes=0)
FROM scan_artifacts WHERE kind='screenshot'`).Scan(
		&out.ScreenshotArtifacts, &out.ScreenshotBytes, &out.ScreenshotZeroBytes,
	); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT count(*)
FROM scan_jobs j
JOIN scan_profiles p ON p.id=j.profile_id
WHERE p.name='http-screenshot'
  AND j.status IN ('queued','running')
  AND COALESCE(j.started_at,j.created_at) < now() - interval '1 hour'
  AND ($1::bigint = 0 OR j.company_id = $1)`, companyID).Scan(&out.StaleScreenshotJobs); err != nil {
		return nil, err
	}
	return out, nil
}
