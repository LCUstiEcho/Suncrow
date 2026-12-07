-- Persist the last successful FOFA account probe so the connector page can
-- show plan/quota details without calling the rate-limited API on every load.
ALTER TABLE asset_source_configs
    ADD COLUMN IF NOT EXISTS last_info JSONB NOT NULL DEFAULT '{}'::jsonb;
