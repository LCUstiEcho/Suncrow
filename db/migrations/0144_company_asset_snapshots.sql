-- Company-level point-in-time asset snapshots.
--
-- summary_json holds the frozen aggregate computed when the snapshot was
-- taken (three-plane counts, external rating distribution, relation stats,
-- coverage and the top missing-field items). Snapshots are immutable; the
-- comparison view reads two rows and diffs their summaries.

CREATE TABLE IF NOT EXISTS company_asset_snapshots (
    id BIGSERIAL PRIMARY KEY,
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    note TEXT NOT NULL DEFAULT '',
    summary_json JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_company_asset_snapshots_company_created
    ON company_asset_snapshots(company_id, created_at DESC, id DESC);
