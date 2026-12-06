-- Link an asset's current screenshot to its scan artifact. The artifact row
-- owns the bytes; assets only keep the reference.

ALTER TABLE assets ADD COLUMN IF NOT EXISTS screenshot_artifact_id BIGINT;

CREATE INDEX IF NOT EXISTS idx_assets_screenshot_artifact
    ON assets (screenshot_artifact_id)
    WHERE screenshot_artifact_id IS NOT NULL;
