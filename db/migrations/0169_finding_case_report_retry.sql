-- Report generation retry/backoff state for auto-generated issue reports.
ALTER TABLE finding_cases
    ADD COLUMN IF NOT EXISTS report_retry_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS report_last_attempt_at TIMESTAMPTZ;
