-- Declarative, signable collection plugins. A plugin is a JSON manifest, not
-- executable code: it declares one HTTP JSON action, an egress allowlist,
-- limits and a field mapping. Operator plugins are Ed25519-signed; unsigned
-- imports are stored disabled until an operator explicitly acknowledges them.

CREATE TABLE IF NOT EXISTS scan_collection_plugin_keys (
    key_id      TEXT PRIMARY KEY,
    label       TEXT NOT NULL DEFAULT '',
    public_key  TEXT NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS scan_collection_plugins (
    id              BIGSERIAL PRIMARY KEY,
    slug            TEXT NOT NULL,
    version         TEXT NOT NULL,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'http_json',
    description     TEXT NOT NULL DEFAULT '',
    license         TEXT NOT NULL DEFAULT '',
    source_url      TEXT NOT NULL DEFAULT '',
    manifest        JSONB NOT NULL,
    manifest_sha256 TEXT NOT NULL,
    key_id          TEXT NOT NULL DEFAULT '',
    signature       TEXT NOT NULL DEFAULT '',
    trust           TEXT NOT NULL DEFAULT 'unsigned'
                    CHECK (trust IN ('signed','unsigned','builtin')),
    enabled         BOOLEAN NOT NULL DEFAULT false,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (slug, version)
);

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugins_enabled
    ON scan_collection_plugins (enabled, slug);

CREATE TABLE IF NOT EXISTS scan_collection_plugin_runs (
    id          BIGSERIAL PRIMARY KEY,
    plugin_id   BIGINT NOT NULL REFERENCES scan_collection_plugins(id) ON DELETE CASCADE,
    company_id  BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    status      TEXT NOT NULL DEFAULT 'running'
                CHECK (status IN ('running','succeeded','partial','failed')),
    targets     INT NOT NULL DEFAULT 0,
    imported    INT NOT NULL DEFAULT 0,
    skipped     INT NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    stats       JSONB NOT NULL DEFAULT '{}',
    created_by  TEXT NOT NULL DEFAULT '',
    started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_scan_collection_plugin_runs_plugin
    ON scan_collection_plugin_runs (plugin_id, started_at DESC);

ALTER TABLE asset_provenance DROP CONSTRAINT IF EXISTS asset_provenance_source_kind_check;
ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
    CHECK (source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','appstore','icp',
        'scopesentry','import','ct','passive_dns','system','legacy','collector'
    ));

ALTER TABLE assets DROP CONSTRAINT IF EXISTS assets_primary_source_kind_check;
ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
    CHECK (primary_source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','appstore','icp',
        'scopesentry','import','ct','passive_dns','system','legacy','collector'
    ));
