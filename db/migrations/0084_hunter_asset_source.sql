-- Hunter is the second external asset-index connector. It reuses the FOFA
-- preview/import tables; only the connector id and field normalization differ.

ALTER TABLE asset_source_configs DROP CONSTRAINT IF EXISTS asset_source_configs_source_check;
ALTER TABLE asset_source_configs ADD CONSTRAINT asset_source_configs_source_check
    CHECK (source IN ('fofa','hunter'));

ALTER TABLE asset_source_queries DROP CONSTRAINT IF EXISTS asset_source_queries_source_check;
ALTER TABLE asset_source_queries ADD CONSTRAINT asset_source_queries_source_check
    CHECK (source IN ('fofa','hunter'));

ALTER TABLE asset_source_runs DROP CONSTRAINT IF EXISTS asset_source_runs_source_check;
ALTER TABLE asset_source_runs ADD CONSTRAINT asset_source_runs_source_check
    CHECK (source IN ('fofa','hunter'));

ALTER TABLE asset_provenance DROP CONSTRAINT IF EXISTS asset_provenance_source_kind_check;
ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
    CHECK (source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));

ALTER TABLE assets DROP CONSTRAINT IF EXISTS assets_primary_source_kind_check;
ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
    CHECK (primary_source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));
