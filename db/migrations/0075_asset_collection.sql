-- Structured asset collection details.
--
-- assets keeps the current-state identity of one asset. These tables keep the
-- parts that are too large or too repetitive to live in a single row: DNS
-- records, certificates, HTTP observations, service banners, ASN/RDAP
-- identities and the relationships between assets. Every row is scoped to an
-- asset and can be deleted with it.

CREATE TABLE IF NOT EXISTS asset_dns_records (
    id          BIGSERIAL PRIMARY KEY,
    asset_id    BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    name        TEXT NOT NULL DEFAULT '',
    record_type TEXT NOT NULL,
    value       TEXT NOT NULL,
    ttl         INTEGER CHECK (ttl IS NULL OR ttl >= 0),
    source      TEXT NOT NULL DEFAULT 'enrich',
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_id, record_type, name, value)
);
CREATE INDEX IF NOT EXISTS idx_asset_dns_records_asset
    ON asset_dns_records (asset_id, record_type);
CREATE INDEX IF NOT EXISTS idx_asset_dns_records_value
    ON asset_dns_records (value);

CREATE TABLE IF NOT EXISTS asset_certificates (
    id                 BIGSERIAL PRIMARY KEY,
    asset_id           BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    fingerprint_sha256 TEXT NOT NULL,
    subject            TEXT NOT NULL DEFAULT '',
    issuer             TEXT NOT NULL DEFAULT '',
    serial             TEXT NOT NULL DEFAULT '',
    sans               TEXT[] NOT NULL DEFAULT '{}',
    not_before         TIMESTAMPTZ,
    not_after          TIMESTAMPTZ,
    chain              JSONB NOT NULL DEFAULT '[]'::jsonb,
    source             TEXT NOT NULL DEFAULT 'tls',
    first_seen         TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_id, fingerprint_sha256)
);
CREATE INDEX IF NOT EXISTS idx_asset_certificates_asset
    ON asset_certificates (asset_id, not_after DESC);
CREATE INDEX IF NOT EXISTS idx_asset_certificates_fingerprint
    ON asset_certificates (fingerprint_sha256);
CREATE INDEX IF NOT EXISTS idx_asset_certificates_issuer
    ON asset_certificates (issuer);

CREATE TABLE IF NOT EXISTS asset_http_details (
    asset_id         BIGINT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
    url              TEXT NOT NULL DEFAULT '',
    final_url        TEXT NOT NULL DEFAULT '',
    status_code      INTEGER,
    content_type     TEXT NOT NULL DEFAULT '',
    server           TEXT NOT NULL DEFAULT '',
    headers          JSONB NOT NULL DEFAULT '{}'::jsonb,
    redirect_chain   JSONB NOT NULL DEFAULT '[]'::jsonb,
    security_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    tls              JSONB NOT NULL DEFAULT '{}'::jsonb,
    body_sha256      TEXT NOT NULL DEFAULT '',
    observed_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    source           TEXT NOT NULL DEFAULT 'enrich'
);
CREATE INDEX IF NOT EXISTS idx_asset_http_details_status
    ON asset_http_details (status_code);
CREATE INDEX IF NOT EXISTS idx_asset_http_details_server
    ON asset_http_details (server);

CREATE TABLE IF NOT EXISTS asset_services (
    id           BIGSERIAL PRIMARY KEY,
    asset_id     BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    ip           TEXT NOT NULL DEFAULT '',
    port         INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    protocol     TEXT NOT NULL DEFAULT 'tcp',
    state        TEXT NOT NULL DEFAULT 'open',
    service_name TEXT NOT NULL DEFAULT '',
    product      TEXT NOT NULL DEFAULT '',
    version      TEXT NOT NULL DEFAULT '',
    cpe          TEXT[] NOT NULL DEFAULT '{}',
    banner       TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    extra        JSONB NOT NULL DEFAULT '{}'::jsonb,
    first_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_id, ip, port, protocol)
);
CREATE INDEX IF NOT EXISTS idx_asset_services_asset
    ON asset_services (asset_id, port);
CREATE INDEX IF NOT EXISTS idx_asset_services_product
    ON asset_services (product, version);

CREATE TABLE IF NOT EXISTS asset_identities (
    id         BIGSERIAL PRIMARY KEY,
    asset_id   BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('asn','rdap','whois','cloud','organization')),
    key        TEXT NOT NULL DEFAULT '',
    value      TEXT NOT NULL DEFAULT '',
    data       JSONB NOT NULL DEFAULT '{}'::jsonb,
    source     TEXT NOT NULL DEFAULT '',
    first_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_id, kind, key)
);
CREATE INDEX IF NOT EXISTS idx_asset_identities_asset
    ON asset_identities (asset_id, kind);
CREATE INDEX IF NOT EXISTS idx_asset_identities_value
    ON asset_identities (kind, value);

CREATE TABLE IF NOT EXISTS asset_relationships (
    id            BIGSERIAL PRIMARY KEY,
    from_asset_id BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    to_asset_id   BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    to_key        TEXT NOT NULL DEFAULT '',
    relation      TEXT NOT NULL,
    source        TEXT NOT NULL DEFAULT '',
    confidence    TEXT NOT NULL DEFAULT 'observed'
                  CHECK (confidence IN ('observed','inferred','candidate')),
    first_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (from_asset_id, relation, to_asset_id, to_key)
);
CREATE INDEX IF NOT EXISTS idx_asset_relationships_from
    ON asset_relationships (from_asset_id, relation);
CREATE INDEX IF NOT EXISTS idx_asset_relationships_to
    ON asset_relationships (to_asset_id, relation);
CREATE INDEX IF NOT EXISTS idx_asset_relationships_key
    ON asset_relationships (to_key);
CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_relationships_key
    ON asset_relationships (from_asset_id, relation, to_key)
    WHERE to_asset_id IS NULL;

-- Identity/CT collection needs its own completion lane. The existing table
-- only allowed dns/http; extend it without rewriting existing rows.
ALTER TABLE asset_completion DROP CONSTRAINT IF EXISTS asset_completion_kind_check;
ALTER TABLE asset_completion ADD CONSTRAINT asset_completion_kind_check
    CHECK (kind IN ('dns','http','identity'));
