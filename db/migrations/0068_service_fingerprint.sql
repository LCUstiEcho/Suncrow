-- nmap -sV already reports product/version/cpe; keep them on the service asset
-- instead of dropping them into the notable-string buffer.
ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS service_product TEXT,
    ADD COLUMN IF NOT EXISTS service_version TEXT,
    ADD COLUMN IF NOT EXISTS service_cpe TEXT[] NOT NULL DEFAULT '{}';
