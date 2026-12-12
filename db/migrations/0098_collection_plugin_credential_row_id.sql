-- The generic secrets-at-rest rotation/backfill framework addresses table rows
-- by an `id` column. Keep plugin_id as the one-row-per-plugin key and add an
-- independent surrogate id so credential values participate in key rotation.

ALTER TABLE scan_collection_plugin_credentials
    ADD COLUMN IF NOT EXISTS id BIGSERIAL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_scan_collection_plugin_credentials_id
    ON scan_collection_plugin_credentials (id);
