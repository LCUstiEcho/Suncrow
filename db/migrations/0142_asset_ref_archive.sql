-- Unassigned governance: archive state for all three asset domains.
-- Archive flags live on asset_refs so external (assets) and resource planes
-- (intranet / cloud) share one state machine. External rows keep assets.id as
-- their local_id mirror (created by 0109's trg_assets_external_ref trigger).

ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ;
ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS archived_by TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS archive_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_asset_refs_plane_owner_live
    ON asset_refs(plane, owner_scope_id)
    WHERE archived_at IS NULL;

-- External list filtering joins assets.id -> asset_refs(plane='external', local_id).
-- uq_asset_refs_local is (plane, kind, local_id), so it cannot serve this join.
CREATE INDEX IF NOT EXISTS idx_asset_refs_plane_local
    ON asset_refs(plane, local_id)
    WHERE local_id IS NOT NULL;
