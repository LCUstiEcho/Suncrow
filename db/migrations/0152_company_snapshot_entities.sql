-- Structured per-entity facts frozen with every company snapshot. Two
-- snapshots can then be diffed into added / disappeared / expired / ownership /
-- coverage / risk / source changes instead of comparing aggregate counters only.

CREATE TABLE IF NOT EXISTS company_asset_snapshot_entities (
    snapshot_id     BIGINT NOT NULL REFERENCES company_asset_snapshots(id) ON DELETE CASCADE,
    company_id      BIGINT NOT NULL,
    ref_id          BIGINT NOT NULL,
    plane           TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT '',
    name            TEXT NOT NULL DEFAULT '',
    owner_scope_id  BIGINT NOT NULL DEFAULT 0,
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    last_seen       TIMESTAMPTZ,
    stale           BOOLEAN NOT NULL DEFAULT false,
    sources         TEXT[] NOT NULL DEFAULT '{}',
    risk_active     INT NOT NULL DEFAULT 0,
    risk_pending    INT NOT NULL DEFAULT 0,
    risk_closed     INT NOT NULL DEFAULT 0,
    PRIMARY KEY (snapshot_id, ref_id)
);

CREATE INDEX IF NOT EXISTS idx_company_snapshot_entities_company
    ON company_asset_snapshot_entities(company_id, snapshot_id);

CREATE INDEX IF NOT EXISTS idx_company_snapshot_entities_plane
    ON company_asset_snapshot_entities(snapshot_id, plane);
