CREATE TABLE IF NOT EXISTS asset_gap_templates (
    plane       TEXT NOT NULL,
    version     INTEGER NOT NULL CHECK (version > 0),
    fields      JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (plane, version)
);

INSERT INTO asset_gap_templates(plane, version, fields) VALUES
('external', 1, '["identity","technology","certificate","screenshot","http_details","owner_scope"]'::jsonb),
('intranet', 1, '["hostname","fqdn","ip_addresses","mac_addresses","operating_system","join_state","workgroup","critical_roles","owner_scope"]'::jsonb),
('cloud', 1, '["tenant","principal_kind","upn","display_name","account_enabled","roles","groups","owner_scope"]'::jsonb)
ON CONFLICT (plane, version) DO NOTHING;

CREATE TABLE IF NOT EXISTS asset_collection_gaps (
    id                BIGSERIAL PRIMARY KEY,
    owner_scope_id    BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    asset_ref_id      BIGINT REFERENCES asset_refs(id) ON DELETE SET NULL,
    plane             TEXT NOT NULL CHECK (plane IN ('external','intranet','cloud')),
    entity_kind       TEXT NOT NULL DEFAULT '',
    entity_name       TEXT NOT NULL DEFAULT '',
    gap_code          TEXT NOT NULL,
    template_version  INTEGER NOT NULL DEFAULT 1,
    missing_fields    TEXT[] NOT NULL DEFAULT '{}',
    reason_category   TEXT NOT NULL CHECK (reason_category IN (
        'not_collected','collection_failed','source_unsupported','source_disabled',
        'no_permission','expired','needs_manual_confirmation'
    )),
    suggested_action  TEXT NOT NULL CHECK (suggested_action IN (
        'complete','rescan','resync','authorize','manual_fix','mark_not_applicable'
    )),
    priority          INTEGER NOT NULL DEFAULT 50 CHECK (priority BETWEEN 0 AND 100),
    status            TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','snoozed','closed')),
    attempt_count     INTEGER NOT NULL DEFAULT 0,
    last_attempt_at   TIMESTAMPTZ,
    first_seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    snoozed_until     TIMESTAMPTZ,
    snooze_reason     TEXT NOT NULL DEFAULT '',
    closed_at         TIMESTAMPTZ,
    close_reason      TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_asset_collection_gaps_identity
    ON asset_collection_gaps (plane, owner_scope_id, COALESCE(asset_ref_id, 0), gap_code);
CREATE INDEX IF NOT EXISTS idx_asset_collection_gaps_queue
    ON asset_collection_gaps (status, priority DESC, last_seen_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_asset_collection_gaps_scope_plane
    ON asset_collection_gaps (owner_scope_id, plane, status, gap_code);
CREATE INDEX IF NOT EXISTS idx_asset_collection_gaps_ref
    ON asset_collection_gaps (asset_ref_id, status)
    WHERE asset_ref_id IS NOT NULL;

DROP TRIGGER IF EXISTS trg_suncrow_data_version ON asset_collection_gaps;
CREATE TRIGGER trg_suncrow_data_version
    AFTER INSERT OR UPDATE OR DELETE ON asset_collection_gaps
    FOR EACH STATEMENT EXECUTE FUNCTION bump_data_version();
