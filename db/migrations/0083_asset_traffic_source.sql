-- Traffic capture is a first-class asset discovery channel: the recording
-- proxy sees hosts, URLs and status codes that no scan job may have covered.
-- Keep it separate from agent/import provenance so the source timeline stays
-- honest about where an asset came from.

ALTER TABLE asset_provenance DROP CONSTRAINT IF EXISTS asset_provenance_source_kind_check;
ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
    CHECK (source_kind IN (
        'manual','scan','agent','traffic','fofa','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));

ALTER TABLE assets DROP CONSTRAINT IF EXISTS assets_primary_source_kind_check;
ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
    CHECK (primary_source_kind IN (
        'manual','scan','agent','traffic','fofa','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));
