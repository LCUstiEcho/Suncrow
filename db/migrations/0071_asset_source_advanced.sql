-- FOFA advanced connector features: multiple accounts, monthly budgets,
-- short-lived query cache and scheduled refresh plans.

ALTER TABLE asset_source_configs
    ADD COLUMN IF NOT EXISTS cache_enabled BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS cache_ttl_seconds INTEGER NOT NULL DEFAULT 900
        CHECK (cache_ttl_seconds BETWEEN 0 AND 86400);

CREATE TABLE IF NOT EXISTS asset_source_accounts (
    id                    BIGSERIAL PRIMARY KEY,
    source                TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    label                 TEXT NOT NULL DEFAULT '',
    email                 TEXT NOT NULL DEFAULT '',
    credential            TEXT NOT NULL DEFAULT '',
    enabled               BOOLEAN NOT NULL DEFAULT true,
    priority              INTEGER NOT NULL DEFAULT 0,
    monthly_query_budget  INTEGER NOT NULL DEFAULT 0 CHECK (monthly_query_budget >= 0),
    monthly_fpoint_budget DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (monthly_fpoint_budget >= 0),
    last_used_at          TIMESTAMPTZ,
    last_test_at          TIMESTAMPTZ,
    last_test_ok          BOOLEAN NOT NULL DEFAULT false,
    last_error            TEXT NOT NULL DEFAULT '',
    last_info             JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_asset_source_accounts_email
    ON asset_source_accounts (source, lower(email))
    WHERE email <> '';
CREATE INDEX IF NOT EXISTS idx_asset_source_accounts_pick
    ON asset_source_accounts (source, enabled, priority DESC, last_used_at NULLS FIRST, id)
    WHERE enabled;

CREATE TABLE IF NOT EXISTS asset_source_account_usage (
    account_id   BIGINT NOT NULL REFERENCES asset_source_accounts(id) ON DELETE CASCADE,
    period_month DATE NOT NULL,
    queries      INTEGER NOT NULL DEFAULT 0 CHECK (queries >= 0),
    fpoints      DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (fpoints >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, period_month)
);

CREATE TABLE IF NOT EXISTS asset_source_query_cache (
    cache_key    TEXT PRIMARY KEY,
    source       TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    payload      JSONB NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    last_hit_at  TIMESTAMPTZ,
    hits         INTEGER NOT NULL DEFAULT 0 CHECK (hits >= 0),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_asset_source_query_cache_expiry
    ON asset_source_query_cache (expires_at);

CREATE TABLE IF NOT EXISTS asset_source_refresh_plans (
    id               BIGSERIAL PRIMARY KEY,
    source           TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    query_id         BIGINT REFERENCES asset_source_queries(id) ON DELETE SET NULL,
    name             TEXT NOT NULL DEFAULT '',
    query            TEXT NOT NULL,
    fields           TEXT NOT NULL DEFAULT '',
    is_full          BOOLEAN NOT NULL DEFAULT false,
    page             INTEGER NOT NULL DEFAULT 1 CHECK (page BETWEEN 1 AND 100),
    pages            INTEGER NOT NULL DEFAULT 1 CHECK (pages BETWEEN 1 AND 20),
    size             INTEGER NOT NULL DEFAULT 100 CHECK (size BETWEEN 1 AND 200),
    interval_minutes INTEGER NOT NULL DEFAULT 360
                     CHECK (interval_minutes BETWEEN 5 AND 43200),
    auto_import      BOOLEAN NOT NULL DEFAULT true,
    authorized       BOOLEAN NOT NULL DEFAULT false,
    authorized_by    TEXT NOT NULL DEFAULT '',
    enabled          BOOLEAN NOT NULL DEFAULT true,
    next_run_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_run_at      TIMESTAMPTZ,
    last_run_id      BIGINT REFERENCES asset_source_runs(id) ON DELETE SET NULL,
    last_status      TEXT NOT NULL DEFAULT '',
    last_error       TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_asset_source_refresh_plans_due
    ON asset_source_refresh_plans (enabled, next_run_at)
    WHERE enabled;
CREATE INDEX IF NOT EXISTS idx_asset_source_refresh_plans_company
    ON asset_source_refresh_plans (company_id, created_at DESC);

ALTER TABLE asset_source_runs
    ADD COLUMN IF NOT EXISTS account_id BIGINT REFERENCES asset_source_accounts(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS refresh_plan_id BIGINT REFERENCES asset_source_refresh_plans(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS api_query_count INTEGER NOT NULL DEFAULT 0
        CHECK (api_query_count >= 0),
    ADD COLUMN IF NOT EXISTS cached_page_count INTEGER NOT NULL DEFAULT 0
        CHECK (cached_page_count >= 0),
    ADD COLUMN IF NOT EXISTS cache_hit BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'manual';

CREATE INDEX IF NOT EXISTS idx_asset_source_runs_account
    ON asset_source_runs (account_id, started_at DESC)
    WHERE account_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_asset_source_refresh_plans_last_run
    ON asset_source_refresh_plans (last_run_id)
    WHERE last_run_id IS NOT NULL;
