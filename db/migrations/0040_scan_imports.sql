-- Audited imports of external scanner output.
--
-- Imported assets are current-state writes with source_kind='import'; they do
-- not create a ScanJob or a finding. scan_import_items keeps the normalized
-- observations and scanner hints that produced the import, including the
-- candidate records that still require evidence review.

CREATE TABLE IF NOT EXISTS scan_imports (
    id               BIGSERIAL PRIMARY KEY,
    company_id       BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    task_id          BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    source_kind      TEXT NOT NULL DEFAULT 'import'
                     CHECK (source_kind IN ('import','scopesentry','manual')),
    format           TEXT NOT NULL,
    filename         TEXT NOT NULL DEFAULT '',
    content_type     TEXT NOT NULL DEFAULT '',
    size_bytes       BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    sha256           TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'processing'
                     CHECK (status IN ('processing','completed','partial','failed')),
    assets_count     INTEGER NOT NULL DEFAULT 0 CHECK (assets_count >= 0),
    observations_count INTEGER NOT NULL DEFAULT 0 CHECK (observations_count >= 0),
    candidates_count INTEGER NOT NULL DEFAULT 0 CHECK (candidates_count >= 0),
    facts_count      INTEGER NOT NULL DEFAULT 0 CHECK (facts_count >= 0),
    skipped_count    INTEGER NOT NULL DEFAULT 0 CHECK (skipped_count >= 0),
    error            TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at      TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_imports_file
    ON scan_imports (
        sha256,
        COALESCE(company_id, 0),
        COALESCE(task_id, 0),
        source_kind
    );
CREATE INDEX IF NOT EXISTS idx_scan_imports_created
    ON scan_imports (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_scan_imports_company
    ON scan_imports (company_id, created_at DESC)
    WHERE company_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS scan_import_items (
    id           BIGSERIAL PRIMARY KEY,
    import_id    BIGINT NOT NULL REFERENCES scan_imports(id) ON DELETE CASCADE,
    asset_id     BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    ordinal      INTEGER NOT NULL CHECK (ordinal >= 0),
    kind         TEXT NOT NULL,
    asset_key    TEXT NOT NULL DEFAULT '',
    record_hash  TEXT NOT NULL,
    is_candidate BOOLEAN NOT NULL DEFAULT false,
    data         JSONB NOT NULL DEFAULT '{}',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (import_id, record_hash)
);

CREATE INDEX IF NOT EXISTS idx_scan_import_items_import
    ON scan_import_items (import_id, ordinal);
CREATE INDEX IF NOT EXISTS idx_scan_import_items_asset
    ON scan_import_items (asset_id, created_at DESC)
    WHERE asset_id IS NOT NULL;
