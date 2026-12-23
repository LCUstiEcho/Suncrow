ALTER TABLE export_jobs
    ADD COLUMN IF NOT EXISTS owner_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS acknowledged_at TIMESTAMPTZ;

UPDATE export_jobs j
SET owner_user_id = u.id
FROM users u
WHERE j.owner_user_id IS NULL
  AND j.created_by = u.username;

CREATE INDEX IF NOT EXISTS idx_export_jobs_owner_created
    ON export_jobs (owner_user_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_export_jobs_owner_unread
    ON export_jobs (owner_user_id, finished_at DESC)
    WHERE status IN ('succeeded','failed') AND acknowledged_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_export_jobs_claim
    ON export_jobs (kind, created_at, id)
    WHERE status = 'queued';
