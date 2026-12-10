-- External asset discovery sources and their completion lane.
--
-- Certificate transparency and passive DNS discover assets without sending
-- traffic to the target. They are separate provenance channels so an operator
-- can tell them apart from direct scans and imports.

ALTER TABLE asset_completion DROP CONSTRAINT IF EXISTS asset_completion_kind_check;
ALTER TABLE asset_completion ADD CONSTRAINT asset_completion_kind_check
    CHECK (kind IN ('dns','http','identity','discovery'));

ALTER TABLE asset_provenance DROP CONSTRAINT IF EXISTS asset_provenance_source_kind_check;
ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
    CHECK (source_kind IN (
        'manual','scan','agent','fofa','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));

ALTER TABLE assets DROP CONSTRAINT IF EXISTS assets_primary_source_kind_check;
ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
    CHECK (primary_source_kind IN (
        'manual','scan','agent','fofa','scopesentry','import',
        'ct','passive_dns','system','legacy'
    ));
