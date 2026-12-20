CREATE TABLE IF NOT EXISTS export_jobs (
    id           BIGSERIAL PRIMARY KEY,
    kind         TEXT NOT NULL DEFAULT 'findings',
    format       TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'queued'
                 CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
    params       JSONB NOT NULL DEFAULT '{}'::jsonb,
    progress     INTEGER NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    stage        TEXT NOT NULL DEFAULT 'queued',
    filename     TEXT NOT NULL DEFAULT '',
    content_type TEXT NOT NULL DEFAULT '',
    result       BYTEA,
    error        TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at   TIMESTAMPTZ,
    heartbeat_at TIMESTAMPTZ,
    finished_at  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_export_jobs_created
    ON export_jobs (created_by, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_export_jobs_active
    ON export_jobs (status, heartbeat_at)
    WHERE status IN ('queued','running');
