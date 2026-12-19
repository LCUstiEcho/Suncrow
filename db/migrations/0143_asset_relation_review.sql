-- Human review verdicts for cross-plane asset relations.
--
-- state stays the provenance dimension (observed / inferred / candidate);
-- review_state records an operator decision and is never derived from state.
-- confirmed_at is kept for backwards compatibility and is only backfilled once
-- so existing rows do not read as unreviewed right after the upgrade.

ALTER TABLE asset_relations
    ADD COLUMN IF NOT EXISTS review_state TEXT NOT NULL DEFAULT 'unreviewed'
        CHECK (review_state IN ('unreviewed', 'confirmed', 'rejected'));
ALTER TABLE asset_relations ADD COLUMN IF NOT EXISTS reviewed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_relations ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
ALTER TABLE asset_relations ADD COLUMN IF NOT EXISTS review_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_asset_relations_scope_review
    ON asset_relations(owner_scope_id, review_state);

UPDATE asset_relations
   SET review_state = 'confirmed'
 WHERE confirmed_at IS NOT NULL
   AND review_state = 'unreviewed';
