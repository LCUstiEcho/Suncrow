-- Scheduled collection-registry synchronization.
--
-- Sources remain manually syncable. A non-zero interval opts a source into
-- the active/passive registry scheduler; zero keeps it manual-only.

ALTER TABLE scan_collection_plugin_sources
    ADD COLUMN IF NOT EXISTS sync_interval_minutes INTEGER NOT NULL DEFAULT 360,
    ADD COLUMN IF NOT EXISTS next_sync_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_attempt_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_status TEXT NOT NULL DEFAULT '';

DO $$
BEGIN
    ALTER TABLE scan_collection_plugin_sources
        ADD CONSTRAINT scan_collection_plugin_sources_interval_check
        CHECK (sync_interval_minutes = 0 OR sync_interval_minutes BETWEEN 15 AND 10080);
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$
BEGIN
    ALTER TABLE scan_collection_plugin_sources
        ADD CONSTRAINT scan_collection_plugin_sources_last_status_check
        CHECK (last_status IN ('', 'success', 'failed'));
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

UPDATE scan_collection_plugin_sources
SET next_sync_at = CASE
        WHEN enabled AND sync_interval_minutes > 0
            THEN COALESCE(last_synced_at, now()) + make_interval(mins => sync_interval_minutes)
        ELSE NULL
    END,
    updated_at = now()
WHERE next_sync_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugin_sources_due
    ON scan_collection_plugin_sources (next_sync_at, id)
    WHERE enabled AND sync_interval_minutes > 0;
