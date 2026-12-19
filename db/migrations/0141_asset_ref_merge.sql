-- Auditable ref -> ref merge for the intranet / cloud resource planes.
-- The merged source row is never deleted: it keeps its identity, references
-- and audit trail, and only records the final target it was folded into.
-- External assets do not use these columns.

ALTER TABLE asset_refs
    ADD COLUMN IF NOT EXISTS merged_into_ref_id BIGINT REFERENCES asset_refs(id) ON DELETE SET NULL;
ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS merged_at TIMESTAMPTZ;
ALTER TABLE asset_refs ADD COLUMN IF NOT EXISTS merged_by TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_asset_refs_merged_into
    ON asset_refs(merged_into_ref_id)
    WHERE merged_into_ref_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_asset_refs_scope_plane_live
    ON asset_refs(owner_scope_id, plane, kind)
    WHERE merged_into_ref_id IS NULL;
