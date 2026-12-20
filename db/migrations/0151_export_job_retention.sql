CREATE INDEX IF NOT EXISTS idx_export_jobs_finished
    ON export_jobs(finished_at)
    WHERE status IN ('succeeded','failed','cancelled');
