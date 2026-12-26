package db

import (
	"context"
	"database/sql"
	"fmt"
)

// assetPrioritySchemaSQL is applied while Open already holds the schema
// advisory lock. The priority v3 rollout cannot safely take the next numbered
// migration slot while another unmerged migration is present in the worktree,
// so this additive DDL is idempotent and independent of schema_migrations.
// Every statement is safe on both fresh and existing installations.
const assetPrioritySchemaSQL = `
ALTER TABLE asset_entry_scores
    ADD COLUMN IF NOT EXISTS score_basis TEXT;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'asset_entry_scores_score_basis_check'
    ) THEN
        ALTER TABLE asset_entry_scores
            ADD CONSTRAINT asset_entry_scores_score_basis_check
            CHECK (score_basis IS NULL OR score_basis IN ('risk_backed','inspection_only','unobserved'));
    END IF;
END;
$$;

CREATE TABLE IF NOT EXISTS finding_priority_proofs (
    finding_id  BIGINT PRIMARY KEY REFERENCES findings(id) ON DELETE CASCADE,
    task_id     BIGINT,
    method      TEXT NOT NULL DEFAULT 'server_proof',
    verified_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Shadow archive of the previously deployed model's snapshot. A model upgrade
-- preserves the prior row here before replacing the live score, so coverage,
-- band migration and Top-K rank changes can be compared offline.
CREATE TABLE IF NOT EXISTS asset_entry_score_shadow (
    shadow_id         BIGSERIAL PRIMARY KEY,
    asset_ref_id      BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    entry_kind        TEXT NOT NULL,
    entry_key         TEXT NOT NULL,
    model_version     TEXT NOT NULL,
    priority_score    DOUBLE PRECISION,
    priority_band     TEXT NOT NULL,
    score_basis       TEXT,
    components_json   JSONB NOT NULL DEFAULT '{}',
    reasons_json      JSONB NOT NULL DEFAULT '[]',
    missing_data_json JSONB NOT NULL DEFAULT '[]',
    source_score_id   BIGINT,
    captured_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_ref_id, entry_kind, entry_key, model_version)
);

CREATE INDEX IF NOT EXISTS idx_asset_entry_score_shadow_model
    ON asset_entry_score_shadow(model_version, priority_score DESC NULLS LAST);

CREATE TABLE IF NOT EXISTS asset_score_recompute_queue (
    asset_id       BIGINT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
    first_dirty_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_dirty_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    reasons        TEXT[] NOT NULL DEFAULT '{}',
    attempts       INTEGER NOT NULL DEFAULT 0,
    last_error     TEXT NOT NULL DEFAULT '',
    available_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    claimed_at     TIMESTAMPTZ,
    claimed_by     TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_asset_score_recompute_queue_ready
    ON asset_score_recompute_queue(available_at, last_dirty_at);

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute(target_asset_id BIGINT, reason TEXT)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    normalized_reason TEXT := COALESCE(NULLIF(btrim(reason), ''), 'evidence');
BEGIN
    IF target_asset_id IS NULL OR target_asset_id <= 0 THEN
        RETURN;
    END IF;
    -- asset_refs.local_id is not always an assets(id): asset-plane refs may
    -- carry their own ref id. Skip ids the queue FK would reject instead of
    -- failing the write that fired this trigger.
    IF NOT EXISTS (SELECT 1 FROM assets WHERE id = target_asset_id) THEN
        RETURN;
    END IF;
    INSERT INTO asset_score_recompute_queue(asset_id, reasons, first_dirty_at, last_dirty_at, available_at)
    VALUES (target_asset_id, ARRAY[normalized_reason], now(), now(), now())
    ON CONFLICT (asset_id) DO UPDATE SET
        last_dirty_at = now(),
        reasons = CASE
            WHEN normalized_reason = ANY(asset_score_recompute_queue.reasons)
                THEN asset_score_recompute_queue.reasons
            ELSE array_append(asset_score_recompute_queue.reasons, normalized_reason)
        END,
        available_at = CASE
            WHEN asset_score_recompute_queue.claimed_at IS NULL THEN now()
            ELSE asset_score_recompute_queue.available_at
        END,
        attempts = CASE
            WHEN asset_score_recompute_queue.claimed_at IS NULL THEN 0
            ELSE asset_score_recompute_queue.attempts
        END,
        last_error = CASE
            WHEN asset_score_recompute_queue.claimed_at IS NULL THEN ''
            ELSE asset_score_recompute_queue.last_error
        END;
END;
$$;

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_child_row()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM enqueue_asset_score_recompute(OLD.asset_id, TG_TABLE_NAME);
        RETURN OLD;
    END IF;
    PERFORM enqueue_asset_score_recompute(NEW.asset_id, TG_TABLE_NAME);
    IF TG_OP = 'UPDATE' AND OLD.asset_id IS DISTINCT FROM NEW.asset_id THEN
        PERFORM enqueue_asset_score_recompute(OLD.asset_id, TG_TABLE_NAME);
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS asset_http_details_enqueue_priority_recompute ON asset_http_details;
CREATE TRIGGER asset_http_details_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON asset_http_details
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_child_row();

DROP TRIGGER IF EXISTS asset_services_enqueue_priority_recompute ON asset_services;
CREATE TRIGGER asset_services_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON asset_services
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_child_row();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_asset_row()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM enqueue_asset_score_recompute(NEW.id, 'asset_profile');
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS assets_enqueue_priority_recompute ON assets;
CREATE TRIGGER assets_enqueue_priority_recompute
AFTER INSERT OR UPDATE OF domain, root_domain, ip, url, service_type, service_name,
    service_product, service_version, service_cpe, open_ports, status_code,
    page_title, technologies, web_server, tls, company_id ON assets
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_asset_row();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_finding()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    raw_ids JSONB;
    asset_id_value BIGINT;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        raw_ids := CASE WHEN jsonb_typeof(OLD.asset_ids) = 'array' THEN OLD.asset_ids ELSE '[]'::jsonb END;
        FOR asset_id_value IN
            SELECT DISTINCT value::bigint FROM jsonb_array_elements_text(raw_ids) AS ids(value)
             WHERE value ~ '^[0-9]+$'
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'finding');
        END LOOP;
        FOR asset_id_value IN
            SELECT DISTINCT ar.local_id
              FROM finding_asset_refs far
              JOIN asset_refs ar ON ar.id = far.asset_ref_id AND ar.plane = 'external'
             WHERE far.finding_id = OLD.id
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'finding');
        END LOOP;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        raw_ids := CASE WHEN jsonb_typeof(NEW.asset_ids) = 'array' THEN NEW.asset_ids ELSE '[]'::jsonb END;
        FOR asset_id_value IN
            SELECT DISTINCT value::bigint FROM jsonb_array_elements_text(raw_ids) AS ids(value)
             WHERE value ~ '^[0-9]+$'
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'finding');
        END LOOP;
        FOR asset_id_value IN
            SELECT DISTINCT ar.local_id
              FROM finding_asset_refs far
              JOIN asset_refs ar ON ar.id = far.asset_ref_id AND ar.plane = 'external'
             WHERE far.finding_id = NEW.id
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'finding');
        END LOOP;
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS findings_enqueue_priority_recompute ON findings;
CREATE TRIGGER findings_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON findings
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_finding();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_finding_ref()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    local_id_value BIGINT;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        SELECT ar.local_id INTO local_id_value FROM asset_refs ar
         WHERE ar.id = OLD.asset_ref_id AND ar.plane = 'external';
        IF local_id_value IS NOT NULL THEN
            PERFORM enqueue_asset_score_recompute(local_id_value, 'finding_ref');
        END IF;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        SELECT ar.local_id INTO local_id_value FROM asset_refs ar
         WHERE ar.id = NEW.asset_ref_id AND ar.plane = 'external';
        IF local_id_value IS NOT NULL THEN
            PERFORM enqueue_asset_score_recompute(local_id_value, 'finding_ref');
        END IF;
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS finding_asset_refs_enqueue_priority_recompute ON finding_asset_refs;
CREATE TRIGGER finding_asset_refs_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON finding_asset_refs
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_finding_ref();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_candidate_key(candidate_key TEXT, candidate_job_id BIGINT)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    matched_id BIGINT;
BEGIN
    IF NULLIF(btrim(candidate_key), '') IS NULL THEN RETURN; END IF;
    FOR matched_id IN
        SELECT DISTINCT a.id
          FROM assets a
          JOIN asset_refs ar ON ar.local_id = a.id AND ar.plane = 'external'
          JOIN scan_jobs j ON j.company_id IS NOT DISTINCT FROM a.company_id
         WHERE j.id = candidate_job_id
           AND (
               lower(rtrim(candidate_key, '/')) IN (
                   lower(rtrim(COALESCE(a.domain,''),'/')),
                   lower(rtrim(COALESCE(a.ip,''),'/')),
                   lower(rtrim(COALESCE(a.url,''),'/')),
                   lower(COALESCE(substring(a.url from '^[A-Za-z]+://([^/:?#]+)'),''))
               )
               OR EXISTS (
                   SELECT 1 FROM asset_services svc
                    WHERE svc.asset_id = a.id
                      AND lower(rtrim(candidate_key,'/')) = lower(
                          CASE WHEN position(':' in COALESCE(NULLIF(svc.ip,''),NULLIF(a.ip,''),a.domain,'')) > 0
                               THEN '['||COALESCE(NULLIF(svc.ip,''),NULLIF(a.ip,''),a.domain,'')||']:'
                               ELSE COALESCE(NULLIF(svc.ip,''),NULLIF(a.ip,''),a.domain,'')||':' END
                          ||svc.port||'/'||svc.protocol
                      )
               )
           )
    LOOP
        PERFORM enqueue_asset_score_recompute(matched_id, 'scan_candidate');
    END LOOP;
END;
$$;

CREATE OR REPLACE FUNCTION scan_candidates_enqueue_priority_recompute()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        PERFORM enqueue_asset_score_recompute_for_candidate_key(OLD.asset_key, OLD.job_id);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        PERFORM enqueue_asset_score_recompute_for_candidate_key(NEW.asset_key, NEW.job_id);
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS scan_candidates_enqueue_priority_recompute ON scan_candidates;
CREATE TRIGGER scan_candidates_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON scan_candidates
FOR EACH ROW EXECUTE FUNCTION scan_candidates_enqueue_priority_recompute();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_risk_intel()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    asset_id_value BIGINT;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        FOR asset_id_value IN
            SELECT DISTINCT value FROM unnest(COALESCE(OLD.matched_assets, '{}'::bigint[])) AS value
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'risk_intel');
        END LOOP;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        FOR asset_id_value IN
            SELECT DISTINCT value FROM unnest(COALESCE(NEW.matched_assets, '{}'::bigint[])) AS value
        LOOP
            PERFORM enqueue_asset_score_recompute(asset_id_value, 'risk_intel');
        END LOOP;
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS risk_intel_cves_enqueue_priority_recompute ON risk_intel_cves;
CREATE TRIGGER risk_intel_cves_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON risk_intel_cves
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_risk_intel();

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_business_impact()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    target_asset_id BIGINT;
BEGIN
    SELECT ar.local_id INTO target_asset_id
      FROM asset_entry_scores es
      JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane = 'external'
     WHERE es.score_id = CASE WHEN TG_OP = 'DELETE' THEN OLD.score_id ELSE NEW.score_id END;
    IF target_asset_id IS NOT NULL THEN
        PERFORM enqueue_asset_score_recompute(target_asset_id, 'business_impact');
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS asset_entry_business_impact_enqueue_priority_recompute ON asset_entry_business_impact;
CREATE TRIGGER asset_entry_business_impact_enqueue_priority_recompute
AFTER INSERT OR UPDATE OR DELETE ON asset_entry_business_impact
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_business_impact();

CREATE TABLE IF NOT EXISTS asset_entry_action_log (
    action_log_id        BIGSERIAL PRIMARY KEY,
    action_id            TEXT NOT NULL DEFAULT '',
    score_id             BIGINT,
    asset_id             BIGINT NOT NULL,
    entry_kind           TEXT NOT NULL DEFAULT '',
    entry_key            TEXT NOT NULL DEFAULT '',
    task_id              BIGINT,
    action_type          TEXT NOT NULL,
    check_categories     TEXT[] NOT NULL DEFAULT '{}',
    result               TEXT NOT NULL CHECK (result IN ('success','success_no_new_info','failed','blocked','rate_limited')),
    planned_at           TIMESTAMPTZ,
    executed_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    new_evidence_ids     JSONB NOT NULL DEFAULT '[]'::jsonb,
    new_fact_count       INTEGER NOT NULL DEFAULT 0,
    new_candidate_count  INTEGER NOT NULL DEFAULT 0,
    new_finding_count    INTEGER NOT NULL DEFAULT 0,
    duration_ms          INTEGER,
    cost_units           DOUBLE PRECISION,
    error_text           TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE asset_entry_action_log ADD COLUMN IF NOT EXISTS entry_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_entry_action_log ADD COLUMN IF NOT EXISTS entry_key  TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_asset_entry_action_log_entry
    ON asset_entry_action_log(asset_id, action_type, executed_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_entry_action_log_score
    ON asset_entry_action_log(score_id, executed_at DESC)
    WHERE score_id IS NOT NULL;

CREATE OR REPLACE FUNCTION enqueue_asset_score_recompute_for_action()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.new_fact_count > 0 OR NEW.new_candidate_count > 0 OR NEW.new_finding_count > 0
       OR jsonb_array_length(NEW.new_evidence_ids) > 0 THEN
        PERFORM enqueue_asset_score_recompute(NEW.asset_id, 'action_new_evidence');
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS asset_entry_action_log_enqueue_priority_recompute ON asset_entry_action_log;
CREATE TRIGGER asset_entry_action_log_enqueue_priority_recompute
AFTER INSERT ON asset_entry_action_log
FOR EACH ROW EXECUTE FUNCTION enqueue_asset_score_recompute_for_action();

-- Model configurations are versioned rows. Exactly one row is active and at
-- most one different row may be selected as the shadow comparator. The scoring
-- engine reads weights, caps, bands, freshness windows, cooldowns and the
-- diversity limit from the active row; effective-score SQL uses the same row
-- through the helper functions below.
CREATE TABLE IF NOT EXISTS asset_priority_model_configs (
    model_version TEXT PRIMARY KEY,
    active        BOOLEAN NOT NULL DEFAULT false,
    shadow        BOOLEAN NOT NULL DEFAULT false,
    description   TEXT NOT NULL DEFAULT '',
    config_json   JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_priority_model_active
    ON asset_priority_model_configs(active) WHERE active;
CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_priority_model_shadow
    ON asset_priority_model_configs(shadow) WHERE shadow;

INSERT INTO asset_priority_model_configs(model_version, active, shadow, description, config_json)
VALUES
(
    'asset-priority-v4',
    false,
    false,
    'Bounded v4 scorer: fixed-denominator weights per branch, continuous component values and a structural inspection-only ceiling.',
    '{
      "algorithm": "bounded_v4",
      "weights": {
        "risk_backed": {"weakness": 60, "exposure": 20, "impact": 10, "inspection_value": 10},
        "inspection_only": {"exposure": 20, "impact": 15, "inspection_value": 65}
      },
      "inspection_only_cap": 59,
      "band_critical": 80,
      "band_high": 60,
      "band_normal": 35,
      "freshness_hours": {"http": 168, "service": 168, "scan_candidate": 336, "risk_signal": 720},
      "cooldown_hours": {"http": 72, "service": 168, "profile": 168},
      "diversity_per_asset": 2
    }'::jsonb
),
(
    'asset-priority-v3',
    false,
    false,
    'Branched v3 scorer: risk-backed and inspection-only branches with inspection value.',
    '{
      "algorithm": "branched_v3",
      "weights": {
        "risk_backed": {"weakness": 45, "exposure": 25, "impact": 15, "inspection_value": 15},
        "inspection_only": {"exposure": 25, "impact": 15, "inspection_value": 15}
      },
      "inspection_only_cap": 59,
      "band_critical": 80,
      "band_high": 60,
      "band_normal": 35,
      "freshness_hours": {"http": 168, "service": 168, "scan_candidate": 336, "risk_signal": 720},
      "cooldown_hours": {"http": 72, "service": 168, "profile": 168},
      "diversity_per_asset": 2
    }'::jsonb
),
(
    'asset-priority-v2',
    false,
    false,
    'Legacy v2 replay scorer: weakness/exposure/impact weights with a 60-point applicability gate.',
    '{
      "algorithm": "legacy_v2",
      "weights": {
        "risk_backed": {"weakness": 50, "exposure": 30, "impact": 20}
      },
      "inspection_only_cap": 59,
      "band_critical": 80,
      "band_high": 60,
      "band_normal": 35,
      "freshness_hours": {"http": 720, "service": 720, "scan_candidate": 720, "risk_signal": 720},
      "cooldown_hours": {"http": 72, "service": 168, "profile": 168},
      "diversity_per_asset": 2
    }'::jsonb
)
ON CONFLICT (model_version) DO NOTHING;

-- One-time default selection for v4. The flag keeps later operator choices
-- (for example deliberately re-activating v3) from being overridden on the
-- next restart. An installation that already runs a custom active model is
-- left alone.
CREATE TABLE IF NOT EXISTS asset_priority_schema_flags (
    flag       TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DO $$
DECLARE
    cur_active TEXT;
BEGIN
    IF EXISTS (SELECT 1 FROM asset_priority_schema_flags WHERE flag = 'model_v4_default') THEN
        RETURN;
    END IF;
    SELECT model_version INTO cur_active FROM asset_priority_model_configs WHERE active LIMIT 1;
    IF cur_active IS NULL OR cur_active = 'asset-priority-v3' THEN
        UPDATE asset_priority_model_configs SET active = false, updated_at = now() WHERE active;
        UPDATE asset_priority_model_configs SET active = true, updated_at = now()
        WHERE model_version = 'asset-priority-v4';
        IF NOT EXISTS (
            SELECT 1 FROM asset_priority_model_configs
            WHERE shadow AND model_version <> 'asset-priority-v2'
        ) THEN
            UPDATE asset_priority_model_configs SET shadow = false, updated_at = now() WHERE shadow;
            UPDATE asset_priority_model_configs SET shadow = true, updated_at = now()
            WHERE model_version = 'asset-priority-v3';
        END IF;
        IF to_regclass('asset_entry_shadow_scores') IS NOT NULL THEN
            DELETE FROM asset_entry_shadow_scores;
        END IF;
    END IF;
    INSERT INTO asset_priority_schema_flags(flag) VALUES ('model_v4_default')
    ON CONFLICT (flag) DO NOTHING;
END $$;

CREATE OR REPLACE FUNCTION asset_priority_active_config()
RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT COALESCE(
        (SELECT config_json FROM asset_priority_model_configs WHERE active LIMIT 1),
        '{}'::jsonb
    )
$$;

CREATE OR REPLACE FUNCTION asset_priority_config_number(key TEXT, fallback DOUBLE PRECISION)
RETURNS DOUBLE PRECISION LANGUAGE sql STABLE AS $$
    SELECT COALESCE(NULLIF(asset_priority_active_config()->>key, '')::double precision, fallback)
$$;

-- Per-entry shadow result computed alongside the live score. It is keyed by
-- the live score_id and shadow model version so repeated recomputes replace the
-- same row instead of growing an unbounded history during ordinary operation.
CREATE TABLE IF NOT EXISTS asset_entry_shadow_scores (
    shadow_score_id       BIGSERIAL PRIMARY KEY,
    score_id              BIGINT NOT NULL REFERENCES asset_entry_scores(score_id) ON DELETE CASCADE,
    asset_ref_id          BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    entry_kind            TEXT NOT NULL,
    entry_key             TEXT NOT NULL,
    active_model_version  TEXT NOT NULL,
    shadow_model_version  TEXT NOT NULL,
    active_score          DOUBLE PRECISION,
    active_band           TEXT NOT NULL,
    active_basis          TEXT NOT NULL,
    shadow_score          DOUBLE PRECISION,
    shadow_band           TEXT NOT NULL,
    shadow_basis          TEXT NOT NULL,
    score_delta           DOUBLE PRECISION,
    shadow_components     JSONB NOT NULL DEFAULT '{}'::jsonb,
    shadow_missing        JSONB NOT NULL DEFAULT '[]'::jsonb,
    evaluated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (score_id, shadow_model_version)
);

CREATE INDEX IF NOT EXISTS idx_asset_entry_shadow_scores_pair
    ON asset_entry_shadow_scores(active_model_version, shadow_model_version, shadow_score DESC NULLS LAST);
CREATE INDEX IF NOT EXISTS idx_asset_entry_shadow_scores_asset
    ON asset_entry_shadow_scores(asset_ref_id);

-- Periodic calibration snapshots. Each row is a reviewable assessment built
-- from observed action outcomes and feedback; model changes still require an
-- explicit new version and activation.
CREATE TABLE IF NOT EXISTS asset_priority_calibration_runs (
    run_id               BIGSERIAL PRIMARY KEY,
    evaluated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    active_model_version TEXT NOT NULL,
    status               TEXT NOT NULL,
    action_total         INTEGER NOT NULL DEFAULT 0,
    assessment_json      JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_asset_priority_calibration_runs_time
    ON asset_priority_calibration_runs(evaluated_at DESC);
`

func ensureAssetPrioritySchema(ctx context.Context, conn *sql.Conn) error {
	// asset_entry_scores is created by migration 0119. Open always runs this
	// additive schema after the migration set, which older-schema fixtures
	// intentionally stop before; skip until the table it extends exists.
	var ready bool
	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('asset_entry_scores') IS NOT NULL`).Scan(&ready); err != nil {
		return fmt.Errorf("check asset priority schema prerequisites: %w", err)
	}
	if !ready {
		return nil
	}
	if _, err := conn.ExecContext(ctx, assetPrioritySchemaSQL); err != nil {
		return fmt.Errorf("ensure asset priority schema: %w", err)
	}
	return nil
}
