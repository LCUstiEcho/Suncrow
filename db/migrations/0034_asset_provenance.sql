-- Asset discovery provenance.
--
-- An asset can be observed by several channels (agent task, direct scan, FOFA,
-- ScopeSentry, manual import). Keep the append-only detail in
-- asset_provenance, and denormalise the winning channel onto assets so lists
-- can filter and render a source badge without joining for every row.

CREATE TABLE IF NOT EXISTS asset_provenance (
    id                  BIGSERIAL PRIMARY KEY,
    asset_id            BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    source_kind         TEXT NOT NULL,
    source_ref          TEXT NOT NULL DEFAULT '',
    engine              TEXT NOT NULL DEFAULT '',
    external_id         TEXT NOT NULL DEFAULT '',
    source_observed_at  TIMESTAMPTZ,
    retrieved_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    confidence          TEXT NOT NULL DEFAULT 'observed',
    metadata            JSONB NOT NULL DEFAULT '{}'
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_provenance_source
    ON asset_provenance(asset_id, source_kind, source_ref, engine, external_id);
CREATE INDEX IF NOT EXISTS idx_asset_provenance_asset
    ON asset_provenance(asset_id, retrieved_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_provenance_kind
    ON asset_provenance(source_kind, retrieved_at DESC);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'asset_provenance_source_kind_check'
    ) THEN
        ALTER TABLE asset_provenance ADD CONSTRAINT asset_provenance_source_kind_check
            CHECK (source_kind IN (
                'manual','scan','agent','fofa','scopesentry','import','system','legacy'
            ));
    END IF;
END $$;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS primary_source_kind TEXT;
UPDATE assets SET primary_source_kind = 'legacy' WHERE primary_source_kind IS NULL;
ALTER TABLE assets ALTER COLUMN primary_source_kind SET DEFAULT 'legacy';
ALTER TABLE assets ALTER COLUMN primary_source_kind SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS primary_source_ref TEXT;
UPDATE assets SET primary_source_ref = '' WHERE primary_source_ref IS NULL;
ALTER TABLE assets ALTER COLUMN primary_source_ref SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN primary_source_ref SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS source_count INTEGER;
UPDATE assets SET source_count = 1 WHERE source_count IS NULL;
ALTER TABLE assets ALTER COLUMN source_count SET DEFAULT 1;
ALTER TABLE assets ALTER COLUMN source_count SET NOT NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'assets_primary_source_kind_check'
    ) THEN
        ALTER TABLE assets ADD CONSTRAINT assets_primary_source_kind_check
            CHECK (primary_source_kind IN (
                'manual','scan','agent','fofa','scopesentry','import','system','legacy'
            ));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'assets_source_count_check'
    ) THEN
        ALTER TABLE assets ADD CONSTRAINT assets_source_count_check
            CHECK (source_count >= 1);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_assets_primary_source
    ON assets(primary_source_kind, type, last_seen DESC);

-- Existing task-linked assets came through an agent task. Assets without any
-- link become legacy rather than being silently attributed to a scan.
INSERT INTO asset_provenance(
    asset_id, source_kind, source_ref, source_observed_at, confidence, metadata
)
SELECT a.id,
       'agent',
       'task:' || t.task_id,
       a.last_seen,
       'observed',
       jsonb_build_object('backfilled', true)
FROM assets a
CROSS JOIN LATERAL unnest(a.task_ids) AS t(task_id)
ON CONFLICT (asset_id, source_kind, source_ref, engine, external_id) DO NOTHING;

INSERT INTO asset_provenance(
    asset_id, source_kind, source_ref, source_observed_at, confidence, metadata
)
SELECT a.id,
       'legacy',
       '',
       a.last_seen,
       'observed',
       jsonb_build_object('backfilled', true)
FROM assets a
WHERE NOT EXISTS (
    SELECT 1 FROM asset_provenance p WHERE p.asset_id = a.id
)
ON CONFLICT (asset_id, source_kind, source_ref, engine, external_id) DO NOTHING;

UPDATE assets a
   SET primary_source_kind = CASE
           WHEN COALESCE(array_length(a.task_ids, 1), 0) > 0 THEN 'agent'
           ELSE 'legacy'
       END,
       primary_source_ref = CASE
           WHEN COALESCE(array_length(a.task_ids, 1), 0) > 0 THEN 'task:' || a.task_ids[1]
           ELSE ''
       END;

UPDATE assets a
   SET source_count = GREATEST(
       1,
       (SELECT count(DISTINCT p.source_kind) FROM asset_provenance p WHERE p.asset_id = a.id)
   );
