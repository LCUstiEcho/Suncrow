-- Passive CDN/WAF preflight cache. Port stages consult this before naabu so a
-- first-seen hostname does not turn into a scan of a shared edge node. Negative
-- results are cached too, which keeps repeated batches cheap.

CREATE TABLE IF NOT EXISTS asset_cdn_preflight (
    host        TEXT PRIMARY KEY,
    cname       TEXT NOT NULL DEFAULT '',
    provider    TEXT NOT NULL DEFAULT '',
    source      TEXT NOT NULL DEFAULT 'dns-cname',
    checked_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_asset_cdn_preflight_expiry
    ON asset_cdn_preflight (expires_at);

CREATE INDEX IF NOT EXISTS idx_asset_cdn_preflight_provider
    ON asset_cdn_preflight (provider)
    WHERE provider <> '';
