-- App Store discovery and ICP enrichment are first-class asset sources. The
-- app connector uses the public iTunes Search API; the ICP connector calls an
-- operator-supplied provider and also accepts manual filing records.

ALTER TABLE asset_source_configs DROP CONSTRAINT IF EXISTS asset_source_configs_source_check;
ALTER TABLE asset_source_configs ADD CONSTRAINT asset_source_configs_source_check
    CHECK (source IN ('fofa','hunter','appstore','icp'));

ALTER TABLE asset_source_queries DROP CONSTRAINT IF EXISTS asset_source_queries_source_check;
ALTER TABLE asset_source_queries ADD CONSTRAINT asset_source_queries_source_check
    CHECK (source IN ('fofa','hunter','appstore','icp'));

ALTER TABLE asset_source_runs DROP CONSTRAINT IF EXISTS asset_source_runs_source_check;
ALTER TABLE asset_source_runs ADD CONSTRAINT asset_source_runs_source_check
    CHECK (source IN ('fofa','hunter','appstore','icp'));

ALTER TABLE asset_provenance DROP CONSTRAINT IF EXISTS asset_provenance_source_kind_check;
ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
    CHECK (source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','appstore','icp',
        'scopesentry','import','ct','passive_dns','system','legacy'
    ));

ALTER TABLE assets DROP CONSTRAINT IF EXISTS assets_primary_source_kind_check;
ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
    CHECK (primary_source_kind IN (
        'manual','scan','agent','traffic','fofa','hunter','appstore','icp',
        'scopesentry','import','ct','passive_dns','system','legacy'
    ));
