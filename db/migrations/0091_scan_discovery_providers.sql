-- External subdomain-discovery provider credentials used by scan nodes.
-- The config column is sealed by db.secrets (AES-256-GCM); the panel never
-- returns the plaintext values.
CREATE TABLE IF NOT EXISTS scan_discovery_configs (
    name       TEXT PRIMARY KEY,
    enabled    BOOLEAN NOT NULL DEFAULT false,
    config     JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO scan_discovery_configs(name, enabled)
VALUES ('subfinder', false)
ON CONFLICT (name) DO NOTHING;
