-- Personal, plane-scoped asset list views. Views are never shared: user_id is
-- always the authenticated principal and disappears with the owning user.

CREATE TABLE IF NOT EXISTS asset_saved_views (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plane       TEXT NOT NULL CHECK (plane IN ('external', 'intranet', 'cloud')),
    name        TEXT NOT NULL,
    query_json  JSONB NOT NULL DEFAULT '{}',
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, plane, name)
);

CREATE INDEX IF NOT EXISTS idx_asset_saved_views_user_plane
    ON asset_saved_views(user_id, plane, updated_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_saved_views_default
    ON asset_saved_views(user_id, plane) WHERE is_default;
