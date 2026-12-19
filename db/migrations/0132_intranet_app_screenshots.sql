-- Intranet web apps can carry the screenshot artifact uploaded by the scan
-- node at the httpx stage. Additive only: existing rows stay NULL until a
-- newer scan observation references a valid artifact.

ALTER TABLE intranet_apps
    ADD COLUMN IF NOT EXISTS screenshot_artifact_id BIGINT
    REFERENCES scan_artifacts(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_intranet_apps_screenshot
    ON intranet_apps(screenshot_artifact_id)
    WHERE screenshot_artifact_id IS NOT NULL;
