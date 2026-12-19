-- Operator-managed tags for intranet/cloud resource refs. External assets keep
-- using assets.tags + idx_assets_tags; this column only serves the plane side.

ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}';

CREATE INDEX IF NOT EXISTS idx_asset_refs_tags
    ON asset_refs USING GIN (tags);
