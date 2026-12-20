-- Operator calibration feedback for external entry priority. Feedback is an
-- auditable, expiring overlay on ranking: it never rewrites the derived score,
-- the score history or any global weight.

CREATE TABLE IF NOT EXISTS asset_entry_priority_feedback (
    feedback_id    BIGSERIAL PRIMARY KEY,
    score_id       BIGINT NOT NULL REFERENCES asset_entry_scores(score_id) ON DELETE CASCADE,
    asset_ref_id   BIGINT NOT NULL,
    verdict        TEXT NOT NULL CHECK (verdict IN ('key','false_positive','defer')),
    reason         TEXT NOT NULL DEFAULT '',
    actor_user_id  BIGINT,
    actor_name     TEXT NOT NULL DEFAULT '',
    model_version  TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at     TIMESTAMPTZ NOT NULL,
    revoked_at     TIMESTAMPTZ,
    revoked_by     TEXT NOT NULL DEFAULT '',
    revoke_reason  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_asset_entry_priority_feedback_active
    ON asset_entry_priority_feedback(score_id, created_at DESC, feedback_id DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_asset_entry_priority_feedback_ref
    ON asset_entry_priority_feedback(asset_ref_id, created_at DESC, feedback_id DESC);
