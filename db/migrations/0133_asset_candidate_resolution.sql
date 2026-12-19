-- Operator decisions on asset_candidates keep their reason, actor and time on
-- the candidate row so the governance UI can show why a candidate was
-- rejected, merged or promoted. Additive only: historical resolved rows keep
-- the empty defaults.

ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolution_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_candidates ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_asset_candidates_pending
    ON asset_candidates(owner_scope_id, plane, updated_at DESC)
    WHERE state = 'pending';
