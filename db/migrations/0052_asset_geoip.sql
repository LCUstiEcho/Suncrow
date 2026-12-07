-- GeoIP country enrichment for the asset country/region ranking.
--
-- country_code is an ISO 3166-1 alpha-2 code resolved from the asset's IP by
-- the optional MaxMind/DB-IP MMDB configured through SUNCROW_GEOIP_DB (or
-- auto-detected under <data>/geoip/*.mmdb). Empty means "not enriched yet";
-- the feature stays off when no database is installed.

ALTER TABLE assets ADD COLUMN IF NOT EXISTS country_code TEXT;
UPDATE assets SET country_code = '' WHERE country_code IS NULL;
ALTER TABLE assets ALTER COLUMN country_code SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN country_code SET NOT NULL;

CREATE INDEX IF NOT EXISTS idx_assets_country_code
    ON assets (country_code, last_seen DESC)
    WHERE country_code <> '';
