-- Durable, asynchronous asset-ingest hooks.
--
-- Every newly inserted asset row records one outbox event inside the same
-- transaction as the asset write. A background dispatcher (one per control
-- plane, guarded by the existing singleton-role lock) fans the event out to
-- matching webhook hooks and delivers it with bounded retries. The asset write
-- never waits for HTTP, and a failed delivery cannot roll back the asset.

CREATE TABLE IF NOT EXISTS asset_ingest_hooks (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    enabled        BOOLEAN NOT NULL DEFAULT true,
    url            TEXT NOT NULL,
    -- HMAC-SHA256 signing secret. Empty means unsigned.
    secret         TEXT NOT NULL DEFAULT '',
    -- Extra request headers (JSON object). Values may carry credentials, so the
    -- column is sealed by the db secret layer like notification channel config.
    headers        JSONB NOT NULL DEFAULT '{}',
    -- Empty = every asset type / every company.
    asset_types    TEXT[] NOT NULL DEFAULT '{}',
    company_ids    BIGINT[] NOT NULL DEFAULT '{}',
    timeout_ms     INTEGER NOT NULL DEFAULT 10000
                   CHECK (timeout_ms BETWEEN 1000 AND 60000),
    max_attempts   INTEGER NOT NULL DEFAULT 5
                   CHECK (max_attempts BETWEEN 1 AND 20),
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_success_at TIMESTAMPTZ,
    last_error     TEXT NOT NULL DEFAULT '',
    last_error_at  TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_ingest_hooks_name
    ON asset_ingest_hooks (lower(name));

DROP TRIGGER IF EXISTS trg_asset_ingest_hooks_upd ON asset_ingest_hooks;
CREATE TRIGGER trg_asset_ingest_hooks_upd BEFORE UPDATE ON asset_ingest_hooks
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE IF NOT EXISTS asset_ingest_events (
    id          BIGSERIAL PRIMARY KEY,
    asset_id    BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    asset_type  TEXT NOT NULL,
    company_id  BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    payload     JSONB NOT NULL,
    fanned_out  BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One asset row is inserted once; this makes the outbox write idempotent even
-- when a caller retries a partially completed batch.
CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_ingest_events_asset
    ON asset_ingest_events (asset_id);
CREATE INDEX IF NOT EXISTS idx_asset_ingest_events_pending
    ON asset_ingest_events (id) WHERE NOT fanned_out;
CREATE INDEX IF NOT EXISTS idx_asset_ingest_events_created
    ON asset_ingest_events (created_at DESC);

CREATE TABLE IF NOT EXISTS asset_ingest_deliveries (
    id              BIGSERIAL PRIMARY KEY,
    event_id        BIGINT NOT NULL REFERENCES asset_ingest_events(id) ON DELETE CASCADE,
    hook_id         BIGINT NOT NULL REFERENCES asset_ingest_hooks(id) ON DELETE CASCADE,
    state           TEXT NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending','sending','delivered','failed')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT NOT NULL DEFAULT '',
    response_status INTEGER,
    delivered_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (event_id, hook_id)
);

CREATE INDEX IF NOT EXISTS idx_asset_ingest_deliveries_due
    ON asset_ingest_deliveries (next_attempt_at, id)
    WHERE state IN ('pending','sending');
CREATE INDEX IF NOT EXISTS idx_asset_ingest_deliveries_hook
    ON asset_ingest_deliveries (hook_id, id DESC);

ALTER TABLE asset_ingest_hooks DROP CONSTRAINT IF EXISTS asset_ingest_hooks_asset_types_check;
ALTER TABLE asset_ingest_hooks ADD CONSTRAINT asset_ingest_hooks_asset_types_check
    CHECK (asset_types <@ ARRAY[
        'root_domain','subdomain','ip','app','service','endpoint'
    ]::TEXT[]);
