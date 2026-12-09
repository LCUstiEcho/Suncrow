-- Per-plan FOFA refresh diffs. Each successful scheduled run is compared with
-- the previous successful run of the same refresh plan so operators can see
-- added, removed and changed index rows without re-reading raw FOFA files.

CREATE TABLE IF NOT EXISTS asset_source_run_diffs (
    id               BIGSERIAL PRIMARY KEY,
    source           TEXT NOT NULL DEFAULT 'fofa' CHECK (source IN ('fofa')),
    refresh_plan_id  BIGINT NOT NULL REFERENCES asset_source_refresh_plans(id) ON DELETE CASCADE,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    run_id           BIGINT NOT NULL REFERENCES asset_source_runs(id) ON DELETE CASCADE,
    previous_run_id  BIGINT REFERENCES asset_source_runs(id) ON DELETE SET NULL,
    baseline         BOOLEAN NOT NULL DEFAULT false,
    added_count      INTEGER NOT NULL DEFAULT 0 CHECK (added_count >= 0),
    removed_count    INTEGER NOT NULL DEFAULT 0 CHECK (removed_count >= 0),
    changed_count    INTEGER NOT NULL DEFAULT 0 CHECK (changed_count >= 0),
    added            JSONB NOT NULL DEFAULT '[]'::jsonb,
    removed          JSONB NOT NULL DEFAULT '[]'::jsonb,
    changed          JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (run_id)
);
CREATE INDEX IF NOT EXISTS idx_asset_source_run_diffs_plan
    ON asset_source_run_diffs (refresh_plan_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_asset_source_run_diffs_company
    ON asset_source_run_diffs (company_id, created_at DESC);

ALTER TABLE asset_source_refresh_plans
    ADD COLUMN IF NOT EXISTS last_diff_id BIGINT REFERENCES asset_source_run_diffs(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS last_diff_baseline BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS last_added_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_removed_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_changed_count INTEGER NOT NULL DEFAULT 0;
