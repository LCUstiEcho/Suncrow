-- NAT pre-translation views for intranet hosts. Local identities already use
-- intranet_identities with identity_source='local'; this migration only adds
-- the remaining network-evidence model without touching historical migrations.

CREATE TABLE IF NOT EXISTS intranet_nat_views (
    id               BIGSERIAL PRIMARY KEY,
    owner_scope_id   BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    host_ref_id      BIGINT REFERENCES intranet_hosts(ref_id) ON DELETE SET NULL,
    view_key         TEXT NOT NULL,
    outside_address  TEXT NOT NULL DEFAULT '',
    outside_port     INTEGER CHECK (outside_port BETWEEN 1 AND 65535),
    inside_address   INET,
    inside_port      INTEGER CHECK (inside_port BETWEEN 1 AND 65535),
    transport        TEXT NOT NULL DEFAULT 'other'
                     CHECK (transport IN ('tcp', 'udp', 'other')),
    protocol         TEXT NOT NULL DEFAULT '',
    source_kind      TEXT NOT NULL DEFAULT '',
    source_ref       TEXT NOT NULL DEFAULT '',
    confidence       DOUBLE PRECISION NOT NULL DEFAULT 1.0
                     CHECK (confidence >= 0 AND confidence <= 1),
    status           TEXT NOT NULL DEFAULT 'active'
                     CHECK (status IN ('active', 'stale', 'deleted')),
    extra            JSONB NOT NULL DEFAULT '{}',
    first_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen        TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, view_key)
);

CREATE INDEX IF NOT EXISTS idx_intranet_nat_views_host
    ON intranet_nat_views(host_ref_id, status);
CREATE INDEX IF NOT EXISTS idx_intranet_nat_views_outside
    ON intranet_nat_views(owner_scope_id, outside_address);
CREATE INDEX IF NOT EXISTS idx_intranet_nat_views_inside
    ON intranet_nat_views(owner_scope_id, inside_address);
