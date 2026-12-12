-- Operator-managed credentials for declarative collection plugins. The signed
-- manifest declares only logical secret names and the HTTP header to populate;
-- values are sealed with the instance secret key and never returned by the API.

CREATE TABLE IF NOT EXISTS scan_collection_plugin_credentials (
    plugin_id  BIGINT PRIMARY KEY REFERENCES scan_collection_plugins(id) ON DELETE CASCADE,
    fields     JSONB NOT NULL DEFAULT '[]'::jsonb,
    secret     JSONB NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
