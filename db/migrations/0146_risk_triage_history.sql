-- Preserve cross-module history when a legacy external asset row is removed.
-- The asset_ref stays addressable for finding and risk links, but its local
-- mirror is detached and the ref is marked archived.

CREATE OR REPLACE FUNCTION sync_external_asset_ref() RETURNS TRIGGER AS $$
DECLARE
    target_scope BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE asset_refs
        SET local_id = NULL,
            archived_at = COALESCE(archived_at, now()),
            archive_reason = CASE
                WHEN archive_reason = '' THEN 'external asset deleted'
                ELSE archive_reason
            END,
            updated_at = now()
        WHERE plane = 'external'
          AND local_id = OLD.id
          AND kind = OLD.type;
        RETURN OLD;
    END IF;

    IF NEW.company_id IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    ELSE
        INSERT INTO asset_owner_scopes(kind, company_id)
        VALUES ('company', NEW.company_id)
        ON CONFLICT (company_id) WHERE kind = 'company' DO NOTHING;
        SELECT id INTO target_scope
        FROM asset_owner_scopes
        WHERE kind = 'company' AND company_id = NEW.company_id;
    END IF;
    IF target_scope IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    END IF;

    IF TG_OP = 'UPDATE' AND (OLD.id <> NEW.id OR OLD.type <> NEW.type) THEN
        UPDATE asset_refs
        SET local_id = NULL,
            archived_at = COALESCE(archived_at, now()),
            archive_reason = CASE
                WHEN archive_reason = '' THEN 'external asset identity changed'
                ELSE archive_reason
            END,
            updated_at = now()
        WHERE plane = 'external'
          AND local_id = OLD.id
          AND kind = OLD.type;
    END IF;

    UPDATE asset_refs
    SET owner_scope_id = target_scope,
        kind = NEW.type,
        ref_key = 'asset:' || NEW.id::text,
        display_name = COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                                NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
        first_seen = LEAST(first_seen, NEW.created_at),
        last_seen = GREATEST(last_seen, NEW.last_seen),
        updated_at = now()
    WHERE plane = 'external' AND local_id = NEW.id AND kind = NEW.type;

    IF NOT FOUND THEN
        INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id,
                               display_name, first_seen, last_seen)
        VALUES (target_scope, 'external', NEW.type, 'asset:' || NEW.id::text, NEW.id,
                COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                         NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
                NEW.created_at, NEW.last_seen)
        ON CONFLICT (owner_scope_id, plane, kind, ref_key) DO UPDATE SET
            local_id = EXCLUDED.local_id,
            archived_at = NULL,
            archived_by = '',
            archive_reason = '',
            display_name = EXCLUDED.display_name,
            first_seen = LEAST(asset_refs.first_seen, EXCLUDED.first_seen),
            last_seen = GREATEST(asset_refs.last_seen, EXCLUDED.last_seen),
            updated_at = now();
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Asset-level exploitability is deliberately separate from evidence_level.
-- "Verified exploitable in an authorised test" is not the same claim as
-- "this asset is confirmed to have been exploited".
ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS exploitability_state TEXT NOT NULL DEFAULT 'not_tested'
    CHECK (exploitability_state IN ('not_tested', 'inconclusive', 'verified', 'failed'));

CREATE TABLE IF NOT EXISTS risk_intel_match_events (
    id                          BIGSERIAL PRIMARY KEY,
    match_id                    BIGINT REFERENCES risk_intel_matches(id) ON DELETE SET NULL,
    cve_id                      TEXT NOT NULL,
    asset_ref_id                BIGINT NOT NULL,
    event_kind                  TEXT NOT NULL
                                CHECK (event_kind IN ('triage', 'evidence', 'finding_link', 'finding_create')),
    from_triage_state           TEXT NOT NULL DEFAULT '',
    to_triage_state             TEXT NOT NULL DEFAULT '',
    from_evidence_level         TEXT NOT NULL DEFAULT '',
    to_evidence_level           TEXT NOT NULL DEFAULT '',
    from_exploitability_state   TEXT NOT NULL DEFAULT '',
    to_exploitability_state     TEXT NOT NULL DEFAULT '',
    reference_kind              TEXT NOT NULL DEFAULT '',
    reference_id                BIGINT,
    reason                      TEXT NOT NULL DEFAULT '',
    actor_user_id               BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_risk_match_events_match
    ON risk_intel_match_events(match_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_risk_match_events_cve_ref
    ON risk_intel_match_events(cve_id, asset_ref_id, created_at DESC);

CREATE TABLE IF NOT EXISTS risk_intel_finding_links (
    id                  BIGSERIAL PRIMARY KEY,
    match_id            BIGINT NOT NULL REFERENCES risk_intel_matches(id) ON DELETE CASCADE,
    cve_id              TEXT NOT NULL,
    asset_ref_id        BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE RESTRICT,
    finding_id          BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    source              TEXT NOT NULL DEFAULT 'manual'
                        CHECK (source IN ('manual', 'created_from_risk')),
    idempotency_key     TEXT NOT NULL DEFAULT '',
    note                TEXT NOT NULL DEFAULT '',
    actor_user_id       BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (match_id, finding_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_intel_finding_links_idempotency
    ON risk_intel_finding_links(match_id, idempotency_key)
    WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_risk_intel_finding_links_finding
    ON risk_intel_finding_links(finding_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_risk_intel_finding_links_ref
    ON risk_intel_finding_links(asset_ref_id, created_at DESC);
