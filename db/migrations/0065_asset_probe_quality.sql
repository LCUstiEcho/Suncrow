-- Asset probe backfill and screenshot quality state.
--
-- probe_* tracks the scan-node httpx refresh lane used for assets that have no
-- task-scoped HTTP probe (for example FOFA imports) and for favicon backfill.
-- screenshot_skip_reason records a terminal quality decision so the screenshot
-- collector does not keep retrying an error page or blank capture.

ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS probe_attempted_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS probe_attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS screenshot_skip_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_assets_probe_pending
    ON assets (probe_attempted_at NULLS FIRST)
    WHERE type = 'service'
      AND url IS NOT NULL
      AND url <> ''
      AND company_id IS NOT NULL;
