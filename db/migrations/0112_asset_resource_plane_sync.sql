-- Resource-plane source lifecycle, scan-plane routing and cross-module refs.

ALTER TABLE asset_plane_sources
    ADD COLUMN IF NOT EXISTS credential TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sync_cursor JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS last_full_sync_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS sync_interval_minutes INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS next_sync_at TIMESTAMPTZ;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'ck_asset_plane_sources_sync_interval'
    ) THEN
        ALTER TABLE asset_plane_sources
            ADD CONSTRAINT ck_asset_plane_sources_sync_interval
            CHECK (sync_interval_minutes BETWEEN 0 AND 43200);
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS asset_plane_source_runs (
    id              BIGSERIAL PRIMARY KEY,
    source_id       BIGINT NOT NULL REFERENCES asset_plane_sources(id) ON DELETE CASCADE,
    mode            TEXT NOT NULL DEFAULT 'manual'
                    CHECK (mode IN ('manual', 'scheduled', 'full', 'incremental')),
    status          TEXT NOT NULL DEFAULT 'running'
                    CHECK (status IN ('running', 'succeeded', 'failed')),
    started_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at     TIMESTAMPTZ,
    duration_ms     INTEGER NOT NULL DEFAULT 0,
    counts          JSONB NOT NULL DEFAULT '{}',
    cursor          JSONB NOT NULL DEFAULT '{}',
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_asset_plane_source_runs_source
    ON asset_plane_source_runs(source_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_plane_sources_next_sync
    ON asset_plane_sources(next_sync_at)
    WHERE enabled AND sync_interval_minutes > 0;

ALTER TABLE task_asset_refs
    ADD COLUMN IF NOT EXISTS source_kind TEXT NOT NULL DEFAULT 'manual';

ALTER TABLE scan_jobs
    ADD COLUMN IF NOT EXISTS asset_plane TEXT NOT NULL DEFAULT 'external',
    ADD COLUMN IF NOT EXISTS network_scope_id BIGINT REFERENCES network_scopes(id) ON DELETE SET NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'ck_scan_jobs_asset_plane'
    ) THEN
        ALTER TABLE scan_jobs
            ADD CONSTRAINT ck_scan_jobs_asset_plane
            CHECK (asset_plane IN ('external', 'intranet'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_scan_jobs_asset_plane
    ON scan_jobs(asset_plane, company_id, network_scope_id);

ALTER TABLE scan_schedules
    ADD COLUMN IF NOT EXISTS asset_plane TEXT NOT NULL DEFAULT 'external',
    ADD COLUMN IF NOT EXISTS network_scope_id BIGINT REFERENCES network_scopes(id) ON DELETE SET NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'ck_scan_schedules_asset_plane'
    ) THEN
        ALTER TABLE scan_schedules
            ADD CONSTRAINT ck_scan_schedules_asset_plane
            CHECK (asset_plane IN ('external', 'intranet'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_scan_schedules_asset_plane
    ON scan_schedules(asset_plane, company_id, network_scope_id);

CREATE OR REPLACE FUNCTION sync_finding_external_asset_refs() RETURNS TRIGGER AS $$
BEGIN
    DELETE FROM finding_asset_refs
    WHERE finding_id = NEW.id AND source_kind = 'external_compat';

    INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind)
    SELECT NEW.id, r.id, 'external_compat'
    FROM jsonb_array_elements_text(COALESCE(NEW.asset_ids, '[]'::jsonb)) e(v)
    JOIN asset_refs r
      ON r.plane = 'external'
     AND r.local_id = CASE WHEN e.v ~ '^[0-9]+$' THEN e.v::bigint ELSE NULL END
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_findings_asset_refs ON findings;
CREATE TRIGGER trg_findings_asset_refs
    AFTER INSERT OR UPDATE OF asset_ids ON findings
    FOR EACH ROW EXECUTE FUNCTION sync_finding_external_asset_refs();

INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind)
SELECT f.id, r.id, 'external_compat'
FROM findings f
CROSS JOIN LATERAL jsonb_array_elements_text(COALESCE(f.asset_ids, '[]'::jsonb)) e(v)
JOIN asset_refs r
  ON r.plane = 'external'
 AND r.local_id = CASE WHEN e.v ~ '^[0-9]+$' THEN e.v::bigint ELSE NULL END
ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION sync_task_external_asset_ref() RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM task_asset_refs
        WHERE task_id = OLD.task_id
          AND asset_ref_id IN (
              SELECT id FROM asset_refs
              WHERE plane = 'external' AND local_id = OLD.asset_id
          )
          AND source_kind = 'external_compat';
        RETURN OLD;
    END IF;

    INSERT INTO task_asset_refs(task_id, asset_ref_id, role, source_kind)
    SELECT NEW.task_id, r.id, 'target', 'external_compat'
    FROM asset_refs r
    WHERE r.plane = 'external' AND r.local_id = NEW.asset_id
    ON CONFLICT (task_id, asset_ref_id, role) DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_task_asset_links_ref ON task_asset_links;
CREATE TRIGGER trg_task_asset_links_ref
    AFTER INSERT OR DELETE ON task_asset_links
    FOR EACH ROW EXECUTE FUNCTION sync_task_external_asset_ref();

INSERT INTO task_asset_refs(task_id, asset_ref_id, role, source_kind)
SELECT l.task_id, r.id, 'target', 'external_compat'
FROM task_asset_links l
JOIN asset_refs r ON r.plane = 'external' AND r.local_id = l.asset_id
ON CONFLICT (task_id, asset_ref_id, role) DO NOTHING;
