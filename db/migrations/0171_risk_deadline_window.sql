-- Separate queue wait from the execution budget for risk verification and
-- validation jobs. deadline_at used to be fixed at creation, so a request that
-- waited in the queue consumed its own execution budget and expired unstarted.
-- deadline_window_seconds remembers the configured budget so claiming a
-- request can grant it in full; queued rows expire only after a day.

ALTER TABLE risk_verification_requests
    ADD COLUMN IF NOT EXISTS deadline_window_seconds INTEGER;

UPDATE risk_verification_requests
SET deadline_window_seconds = GREATEST(1, ROUND(EXTRACT(EPOCH FROM (deadline_at - created_at)))::int)
WHERE deadline_window_seconds IS NULL AND deadline_at IS NOT NULL;

ALTER TABLE risk_validation_jobs
    ADD COLUMN IF NOT EXISTS deadline_window_seconds INTEGER;

UPDATE risk_validation_jobs
SET deadline_window_seconds = GREATEST(1, ROUND(EXTRACT(EPOCH FROM (deadline_at - created_at)))::int)
WHERE deadline_window_seconds IS NULL AND deadline_at IS NOT NULL;
