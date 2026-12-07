-- Automatic screenshot backfill needs to remember when an asset was last
-- queued. Without this, a page that cannot be captured would be retried on
-- every collector tick and create an endless stream of scan jobs.

ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS screenshot_attempted_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_assets_screenshot_pending
    ON assets (screenshot_attempted_at NULLS FIRST)
    WHERE type = 'service'
      AND url IS NOT NULL
      AND screenshot_artifact_id IS NULL;
