-- Built-in asset maintenance workflows (automatic screenshots and asset
-- refresh) used to run on hard-coded tickers with no operator controls.
-- They are now real schedules: enabled state, cron cadence, timezone, next run
-- and the last run outcome are stored here and surfaced on the Scheduled jobs
-- page. The scheduler claims due rows and runs the matching collector.
CREATE TABLE IF NOT EXISTS scan_maintenance_schedules (
    key           TEXT PRIMARY KEY,
    name          TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    enabled       BOOLEAN NOT NULL DEFAULT true,
    cron_expr     TEXT NOT NULL,
    timezone      TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    next_run_at   TIMESTAMPTZ,
    last_run_at   TIMESTAMPTZ,
    last_status   TEXT NOT NULL DEFAULT '',
    last_message   TEXT NOT NULL DEFAULT '',
    last_jobs     INTEGER NOT NULL DEFAULT 0,
    updated_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO scan_maintenance_schedules (key, name, description, enabled, cron_expr, timezone, next_run_at)
VALUES
    ('auto-screenshot', 'Automatic screenshots',
     'Capture missing HTTP screenshots for library assets, grouped by company.',
     true, '*/5 * * * *', 'Asia/Shanghai', now()),
    ('asset-refresh', 'Asset refresh',
     'Refresh HTTP status, title, web server and favicon for library assets.',
     true, '*/30 * * * *', 'Asia/Shanghai', now())
ON CONFLICT (key) DO NOTHING;

-- The screenshot pipeline was suppressed by an httpx flag conflict, so its
-- retry budget belongs to failures that never had a chance. Give plausibly
-- capturable responses a fresh budget once the fixed collector is deployed.
UPDATE assets
SET screenshot_attempts = 0,
    screenshot_attempted_at = NULL
WHERE screenshot_artifact_id IS NULL
  AND COALESCE(screenshot_skip_reason, '') = ''
  AND COALESCE(status_code, 0) BETWEEN 200 AND 399;

-- Favicon backfill also spent its attempts before only 2xx/3xx pages were
-- eligible. Reset those rows so the narrowed, fixed collector can try again.
UPDATE assets
SET probe_attempts = 0,
    probe_attempted_at = NULL
WHERE COALESCE(favicon_mmh3, '') = ''
  AND (
      status_code BETWEEN 200 AND 399
      OR (status_code IS NULL AND cardinality(COALESCE(task_ids, '{}')) = 0)
  );
