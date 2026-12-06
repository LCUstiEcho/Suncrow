-- External asset-index connectors. FOFA is the first source; the schema keeps
-- room for later connectors without treating them as scan engines.
--
-- asset_source_runs is a query preview batch. Imported assets keep their
-- provenance independently, so deleting a preview batch never removes source
-- history from the asset library.

CREATE TABLE IF NOT EXISTS asset_source_configs (
    source       TEXT PRIMARY KEY CHECK (source IN ('fofa')),
    enabled      BOOLEAN NOT NULL DEFAULT false,
    base_url     TEXT NOT NULL DEFAULT 'https://fofa.info',
    credential   TEXT NOT NULL DEFAULT '',
    last_test_at TIMESTAMPTZ,
    last_test_ok BOOLEAN NOT NULL DEFAULT false,
    last_error   TEXT NOT NULL DEFAULT '',
    updated_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS asset_source_queries (
    id          BIGSERIAL PRIMARY KEY,
    source      TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    company_id  BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    name        TEXT NOT NULL DEFAULT '',
    query       TEXT NOT NULL,
    fields      TEXT NOT NULL DEFAULT '',
    is_full     BOOLEAN NOT NULL DEFAULT false,
    page_size   INTEGER NOT NULL DEFAULT 100 CHECK (page_size BETWEEN 1 AND 200),
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_asset_source_queries_company
    ON asset_source_queries (company_id, updated_at DESC)
    WHERE company_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS asset_source_runs (
    id               BIGSERIAL PRIMARY KEY,
    source           TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    query_id         BIGINT REFERENCES asset_source_queries(id) ON DELETE SET NULL,
    company_id       BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    query            TEXT NOT NULL,
    qbase64          TEXT NOT NULL,
    fields           TEXT NOT NULL DEFAULT '',
    full_search      BOOLEAN NOT NULL DEFAULT false,
    page             INTEGER NOT NULL DEFAULT 1 CHECK (page >= 1),
    size             INTEGER NOT NULL DEFAULT 100 CHECK (size BETWEEN 1 AND 200),
    status           TEXT NOT NULL DEFAULT 'running'
                     CHECK (status IN ('running','succeeded','failed','imported','partial')),
    total            INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    returned_count   INTEGER NOT NULL DEFAULT 0 CHECK (returned_count >= 0),
    imported_count   INTEGER NOT NULL DEFAULT 0 CHECK (imported_count >= 0),
    skipped_count    INTEGER NOT NULL DEFAULT 0 CHECK (skipped_count >= 0),
    consumed_fpoint  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (consumed_fpoint >= 0),
    error            TEXT NOT NULL DEFAULT '',
    raw_uri          TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL DEFAULT '',
    started_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_asset_source_runs_created
    ON asset_source_runs (started_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_asset_source_runs_company
    ON asset_source_runs (company_id, started_at DESC)
    WHERE company_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS asset_source_run_items (
    id          BIGSERIAL PRIMARY KEY,
    run_id      BIGINT NOT NULL REFERENCES asset_source_runs(id) ON DELETE CASCADE,
    ordinal     INTEGER NOT NULL CHECK (ordinal >= 0),
    external_id TEXT NOT NULL DEFAULT '',
    host        TEXT NOT NULL DEFAULT '',
    domain      TEXT NOT NULL DEFAULT '',
    ip          TEXT NOT NULL DEFAULT '',
    port        INTEGER CHECK (port IS NULL OR port BETWEEN 0 AND 65535),
    protocol    TEXT NOT NULL DEFAULT '',
    title       TEXT NOT NULL DEFAULT '',
    server      TEXT NOT NULL DEFAULT '',
    observed_at TIMESTAMPTZ,
    raw         JSONB NOT NULL DEFAULT '{}',
    asset_id    BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    imported    BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (run_id, ordinal)
);
CREATE INDEX IF NOT EXISTS idx_asset_source_run_items_external
    ON asset_source_run_items (run_id, external_id);
CREATE INDEX IF NOT EXISTS idx_asset_source_run_items_asset
    ON asset_source_run_items (asset_id)
    WHERE asset_id IS NOT NULL;
