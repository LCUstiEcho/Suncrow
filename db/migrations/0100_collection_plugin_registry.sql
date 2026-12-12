-- Distribution, review and revocation for declarative collection plugins.
--
-- A registry source is an operator-configured HTTPS index of signed manifests.
-- The catalog is a quarantine: nothing becomes runnable until a SystemAdmin
-- approves it. Revocations are evaluated on every run, so a revoked version
-- stops immediately even if it was installed earlier.

CREATE TABLE IF NOT EXISTS scan_collection_plugin_sources (
    id                BIGSERIAL PRIMARY KEY,
    name              TEXT NOT NULL,
    index_url         TEXT NOT NULL,
    revocation_url    TEXT NOT NULL DEFAULT '',
    require_signature BOOLEAN NOT NULL DEFAULT true,
    auto_approve      BOOLEAN NOT NULL DEFAULT false,
    allow_http        BOOLEAN NOT NULL DEFAULT false,
    enabled           BOOLEAN NOT NULL DEFAULT true,
    last_synced_at    TIMESTAMPTZ,
    last_error        TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (index_url)
);

CREATE TABLE IF NOT EXISTS scan_collection_plugin_catalog (
    id                 BIGSERIAL PRIMARY KEY,
    source_id          BIGINT NOT NULL REFERENCES scan_collection_plugin_sources(id) ON DELETE CASCADE,
    slug               TEXT NOT NULL,
    version            TEXT NOT NULL,
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    license            TEXT NOT NULL DEFAULT '',
    manifest           JSONB NOT NULL,
    manifest_sha256    TEXT NOT NULL,
    key_id             TEXT NOT NULL DEFAULT '',
    signature          TEXT NOT NULL DEFAULT '',
    trust              TEXT NOT NULL DEFAULT 'unsigned'
                       CHECK (trust IN ('signed','unsigned')),
    status             TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending','approved','rejected','installed')),
    review_note        TEXT NOT NULL DEFAULT '',
    reviewed_by        TEXT NOT NULL DEFAULT '',
    reviewed_at        TIMESTAMPTZ,
    installed_plugin_id BIGINT,
    fetched_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (slug, version)
);

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugin_catalog_source
    ON scan_collection_plugin_catalog (source_id, status, slug, version);

CREATE TABLE IF NOT EXISTS scan_collection_plugin_revocations (
    id              BIGSERIAL PRIMARY KEY,
    slug            TEXT NOT NULL,
    version         TEXT NOT NULL DEFAULT '',
    manifest_sha256 TEXT NOT NULL DEFAULT '',
    reason          TEXT NOT NULL,
    severity        TEXT NOT NULL DEFAULT 'high'
                    CHECK (severity IN ('low','medium','high','critical')),
    source_id       BIGINT REFERENCES scan_collection_plugin_sources(id) ON DELETE SET NULL,
    source_kind     TEXT NOT NULL DEFAULT 'local'
                    CHECK (source_kind IN ('local','registry')),
    key_id          TEXT NOT NULL DEFAULT '',
    signature       TEXT NOT NULL DEFAULT '',
    active          BOOLEAN NOT NULL DEFAULT true,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (slug, version, manifest_sha256)
);

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugin_revocations_active
    ON scan_collection_plugin_revocations (active, slug, version);

CREATE TABLE IF NOT EXISTS scan_collection_plugin_audit (
    id          BIGSERIAL PRIMARY KEY,
    action      TEXT NOT NULL,
    plugin_id   BIGINT,
    catalog_id  BIGINT,
    source_id   BIGINT,
    slug        TEXT NOT NULL DEFAULT '',
    version     TEXT NOT NULL DEFAULT '',
    actor       TEXT NOT NULL DEFAULT '',
    detail      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugin_audit_created
    ON scan_collection_plugin_audit (created_at DESC);

ALTER TABLE scan_collection_plugins
    ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'manual'
        CHECK (origin IN ('manual','registry')),
    ADD COLUMN IF NOT EXISTS source_id BIGINT
        REFERENCES scan_collection_plugin_sources(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS catalog_id BIGINT
        REFERENCES scan_collection_plugin_catalog(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS revoked_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugins_slug
    ON scan_collection_plugins (slug, enabled);
