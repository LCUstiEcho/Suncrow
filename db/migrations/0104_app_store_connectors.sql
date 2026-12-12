-- Authorized mobile-app discovery connectors.
--
-- The public iTunes Search API stays on the legacy appstore config. Android,
-- mini-program and Harmony sources usually have different endpoints and
-- credentials, so they are first-class rows instead of one shared base URL.
-- Credentials are sealed by the application (AES-GCM); the API never returns
-- them after save.

CREATE TABLE IF NOT EXISTS app_store_connectors (
    id          BIGSERIAL PRIMARY KEY,
    platform    TEXT NOT NULL CHECK (platform IN ('ios','android','miniprogram','harmony')),
    name        TEXT NOT NULL DEFAULT '',
    base_url    TEXT NOT NULL DEFAULT '',
    credential  TEXT NOT NULL DEFAULT '',
    enabled     BOOLEAN NOT NULL DEFAULT true,
    priority    INTEGER NOT NULL DEFAULT 0,
    last_test_at TIMESTAMPTZ,
    last_test_ok BOOLEAN NOT NULL DEFAULT false,
    last_error  TEXT NOT NULL DEFAULT '',
    last_info   JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_app_store_connectors_name
    ON app_store_connectors (platform, lower(name))
    WHERE name <> '';

CREATE INDEX IF NOT EXISTS idx_app_store_connectors_pick
    ON app_store_connectors (platform, enabled, priority DESC, id)
    WHERE enabled;
