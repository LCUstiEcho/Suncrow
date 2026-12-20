-- Link a collection gap back to the concrete source and make repeated
-- collection checks visible without creating duplicate queue items.

ALTER TABLE asset_collection_gaps
    ADD COLUMN IF NOT EXISTS source_id BIGINT REFERENCES asset_plane_sources(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_asset_collection_gaps_source
    ON asset_collection_gaps(source_id)
    WHERE source_id IS NOT NULL;
