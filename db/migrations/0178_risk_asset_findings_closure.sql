-- Matching semantics are stored separately from the display-oriented CPE
-- list. NULL means no NVD rule set has been received; an explicit empty
-- configuration set means NVD was received and supplied no machine rule.
ALTER TABLE risk_intel_cves
    ADD COLUMN IF NOT EXISTS match_rules JSONB;

-- The canonical findings list orders by time while excluding duplicate
-- observations. Keep the general time index for exports and history views.
CREATE INDEX IF NOT EXISTS idx_findings_canonical_time
    ON findings(created_at DESC, id DESC)
    WHERE duplicate_of IS NULL;

-- Debounced, durable work state for automatic external collection-gap
-- refreshes. One row coalesces all completion events for a company scope.
CREATE TABLE IF NOT EXISTS asset_gap_refresh_state (
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    plane               TEXT NOT NULL DEFAULT 'external' CHECK (plane = 'external'),
    requested_seq       BIGINT NOT NULL DEFAULT 0 CHECK (requested_seq >= 0),
    completed_seq       BIGINT NOT NULL DEFAULT 0 CHECK (completed_seq >= 0),
    first_requested_at  TIMESTAMPTZ,
    last_requested_at   TIMESTAMPTZ,
    available_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_owner         TEXT NOT NULL DEFAULT '',
    lease_until         TIMESTAMPTZ,
    attempt_count       INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    last_error          TEXT NOT NULL DEFAULT '',
    last_success_at     TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_scope_id, plane),
    CHECK (completed_seq <= requested_seq)
);

CREATE INDEX IF NOT EXISTS idx_asset_gap_refresh_ready
    ON asset_gap_refresh_state(available_at, owner_scope_id, plane)
    WHERE requested_seq > completed_seq;

CREATE OR REPLACE FUNCTION enqueue_external_asset_gap_refresh(scope_id BIGINT)
RETURNS void AS $$
BEGIN
    INSERT INTO asset_gap_refresh_state(
        owner_scope_id, plane, requested_seq, completed_seq,
        first_requested_at, last_requested_at, available_at, updated_at
    )
    SELECT asset_owner_scopes.id, 'external', 1, 0,
           now(), now(), now() + interval '5 seconds', now()
    FROM asset_owner_scopes
    WHERE asset_owner_scopes.id = scope_id
      AND asset_owner_scopes.kind = 'company'
      AND asset_owner_scopes.company_id > 0
    ON CONFLICT (owner_scope_id, plane) DO UPDATE SET
        requested_seq = asset_gap_refresh_state.requested_seq + 1,
        first_requested_at = COALESCE(asset_gap_refresh_state.first_requested_at, now()),
        last_requested_at = now(),
        available_at = LEAST(
            COALESCE(asset_gap_refresh_state.first_requested_at, now()) + interval '60 seconds',
            now() + interval '5 seconds'
        ),
        updated_at = now();
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION trigger_asset_ref_gap_refresh()
RETURNS trigger AS $$
BEGIN
    IF TG_OP <> 'INSERT' AND OLD.plane = 'external' THEN
        PERFORM enqueue_external_asset_gap_refresh(OLD.owner_scope_id);
    END IF;
    IF TG_OP <> 'DELETE' AND NEW.plane = 'external' THEN
        PERFORM enqueue_external_asset_gap_refresh(NEW.owner_scope_id);
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS asset_refs_enqueue_gap_refresh ON asset_refs;
CREATE TRIGGER asset_refs_enqueue_gap_refresh
AFTER INSERT OR DELETE OR UPDATE OF owner_scope_id, archived_at, merged_into_ref_id
ON asset_refs
FOR EACH ROW
EXECUTE FUNCTION trigger_asset_ref_gap_refresh();
