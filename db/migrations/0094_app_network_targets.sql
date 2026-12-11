-- APP assets carry store metadata, not a network address. Operators can link
-- one app to the domains/IPs/URLs that actually serve it; company-asset scan
-- scope expansion follows these links. Every target still passes the normal
-- company/task authorization check before a job can start.

CREATE TABLE IF NOT EXISTS app_network_targets (
    id           BIGSERIAL PRIMARY KEY,
    app_asset_id BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    company_id   BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    target_type  TEXT NOT NULL
                 CHECK (target_type IN ('root_domain','subdomain','ip','cidr','url')),
    value        TEXT NOT NULL,
    source       TEXT NOT NULL DEFAULT 'manual',
    source_ref   TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (app_asset_id, target_type, value)
);

CREATE INDEX IF NOT EXISTS idx_app_network_targets_company
    ON app_network_targets (company_id, target_type);

CREATE INDEX IF NOT EXISTS idx_app_network_targets_value
    ON app_network_targets (value);
