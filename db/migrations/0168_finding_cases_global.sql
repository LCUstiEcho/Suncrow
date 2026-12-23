-- Globalize finding cases into relation-driven issues (parent/child aggregation).
--
-- Expand-contract: the physical column finding_cases.task_id is kept as the
-- *origin* task id (nullable, ON DELETE SET NULL) so existing readers that
-- filter by task_id keep working during the rollout. New global readers never
-- require a task. Events and reviews follow the same rule.

-- 1. finding_cases: derived caches, report state, grouping and provenance columns.
ALTER TABLE finding_cases
    ADD COLUMN IF NOT EXISTS root_cause TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS primary_finding_id BIGINT NULL,
    ADD COLUMN IF NOT EXISTS group_kind TEXT NOT NULL DEFAULT 'legacy',
    ADD COLUMN IF NOT EXISTS relation_summary TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS severity_mode TEXT NOT NULL DEFAULT 'derived_max',
    ADD COLUMN IF NOT EXISTS severity_confirmed_value TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS severity_confirmed_stale BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS severity_rationale TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS severity_confirmed_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS severity_confirmed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS report_mode TEXT NOT NULL DEFAULT 'auto',
    ADD COLUMN IF NOT EXISTS report_dirty BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS report_zh TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS report_status TEXT NOT NULL DEFAULT 'none',
    ADD COLUMN IF NOT EXISTS report_source_digest TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS report_generated_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS report_generated_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS report_generation_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS report_generation_started_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS report_last_error TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS member_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS effective_member_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS asset_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS task_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS source_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS company_id BIGINT NULL,
    ADD COLUMN IF NOT EXISTS status_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS verification_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS retest_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS recomputed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS restored_from_case_id BIGINT NULL,
    ADD COLUMN IF NOT EXISTS split_from_case_id BIGINT NULL;

-- The old report_version column remains the current version pointer; 0 means
-- "no stored version" after backfill (see the backfill block below).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'finding_cases_primary_finding_fk') THEN
        ALTER TABLE finding_cases
            ADD CONSTRAINT finding_cases_primary_finding_fk
            FOREIGN KEY (primary_finding_id) REFERENCES findings(id) ON DELETE SET NULL;
    END IF;
END $$;

-- 2. Origin-task references become nullable and stop cascading deletes.
DO $$
DECLARE
    c RECORD;
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['finding_cases', 'finding_case_events', 'finding_case_reviews'] LOOP
        EXECUTE format('ALTER TABLE %I ALTER COLUMN task_id DROP NOT NULL', tbl);
        FOR c IN
            SELECT conname FROM pg_constraint
            WHERE conrelid = ('public.' || tbl)::regclass AND contype = 'f'
              AND confrelid = 'public.tasks'::regclass
        LOOP
            EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', tbl, c.conname);
        END LOOP;
        IF NOT EXISTS (
            SELECT 1 FROM pg_constraint
            WHERE conname = tbl || '_origin_task_fk'
        ) THEN
            EXECUTE format(
                'ALTER TABLE %I ADD CONSTRAINT %I FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE SET NULL',
                tbl, tbl || '_origin_task_fk'
            );
        END IF;
    END LOOP;
END $$;

-- Reviews keep an audit trail after the reviewed finding is physically deleted.
ALTER TABLE finding_case_reviews ALTER COLUMN finding_id DROP NOT NULL;
ALTER TABLE finding_case_reviews
    ADD COLUMN IF NOT EXISTS finding_ref BIGINT NULL,
    ADD COLUMN IF NOT EXISTS finding_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb;
UPDATE finding_case_reviews SET finding_ref = finding_id WHERE finding_ref IS NULL AND finding_id IS NOT NULL;
DO $$
DECLARE c RECORD;
BEGIN
    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'public.finding_case_reviews'::regclass AND contype = 'f'
          AND confrelid = 'public.findings'::regclass
    LOOP
        EXECUTE format('ALTER TABLE finding_case_reviews DROP CONSTRAINT %I', c.conname);
    END LOOP;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'finding_case_reviews_finding_fk') THEN
        ALTER TABLE finding_case_reviews
            ADD CONSTRAINT finding_case_reviews_finding_fk
            FOREIGN KEY (finding_id) REFERENCES findings(id) ON DELETE SET NULL;
    END IF;
END $$;

-- 3. Members carry the relation/match metadata of the edge that put them here.
ALTER TABLE finding_case_members
    ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT 'member',
    ADD COLUMN IF NOT EXISTS match_kind TEXT NOT NULL DEFAULT 'legacy',
    ADD COLUMN IF NOT EXISTS confidence DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS reason TEXT NOT NULL DEFAULT '';

-- 4. Relation edges: the real "why are they grouped" fact. Both endpoints are
--    composite-FK bound to the membership of the same case.
CREATE TABLE IF NOT EXISTS finding_case_relations (
    id            BIGSERIAL PRIMARY KEY,
    case_id       BIGINT NOT NULL REFERENCES finding_cases(id) ON DELETE CASCADE,
    finding_a     BIGINT NOT NULL,
    finding_b     BIGINT NOT NULL,
    relation_kind TEXT NOT NULL CHECK (relation_kind IN (
        'fingerprint_duplicate', 'same_root_cause', 'composite_escalation',
        'related_manual', 'legacy_manual')),
    direction     TEXT NOT NULL DEFAULT 'none' CHECK (direction IN ('none', 'a_to_b', 'b_to_a')),
    confidence    DOUBLE PRECISION,
    rationale     TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'manual' CHECK (source IN (
        'auto_fingerprint', 'auto_semantic', 'ai_suggestion', 'manual', 'legacy')),
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (finding_a < finding_b),
    UNIQUE (case_id, finding_a, finding_b, relation_kind),
    FOREIGN KEY (case_id, finding_a) REFERENCES finding_case_members(case_id, finding_id) ON DELETE CASCADE,
    FOREIGN KEY (case_id, finding_b) REFERENCES finding_case_members(case_id, finding_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_finding_case_relations_case ON finding_case_relations(case_id);

-- 5. Global permanent pair blockers. The legacy task-scoped table stays for the
--    old code path during the rollout; new code writes/reads the global table
--    and checks both.
CREATE TABLE IF NOT EXISTS finding_case_blocks_global (
    finding_a  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    finding_b  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    reason     TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (finding_a, finding_b),
    CHECK (finding_a < finding_b)
);
INSERT INTO finding_case_blocks_global(finding_a, finding_b, reason, created_by, created_at)
SELECT finding_a, finding_b, COALESCE(max(reason), ''), COALESCE(max(created_by), ''), min(created_at)
FROM finding_case_blocks
GROUP BY finding_a, finding_b
ON CONFLICT (finding_a, finding_b) DO NOTHING;

-- 6. Immutable closure snapshot taken BEFORE any member/relation is removed.
CREATE TABLE IF NOT EXISTS finding_case_closures (
    case_id             BIGINT PRIMARY KEY REFERENCES finding_cases(id) ON DELETE CASCADE,
    reason              TEXT NOT NULL DEFAULT '',
    actor               TEXT NOT NULL DEFAULT '',
    closed_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    removed_finding_id  BIGINT NULL,
    merged_into_case_id BIGINT NULL,
    split_from_case_id  BIGINT NULL,
    members             JSONB NOT NULL DEFAULT '[]'::jsonb,
    relations           JSONB NOT NULL DEFAULT '[]'::jsonb,
    group_kind          TEXT NOT NULL DEFAULT 'legacy',
    severity_mode       TEXT NOT NULL DEFAULT 'derived_max',
    severity            TEXT NOT NULL DEFAULT '',
    report_version      BIGINT NOT NULL DEFAULT 0
);

-- 7. Suggestions (merge / detach), never applied automatically when source='ai'.
CREATE TABLE IF NOT EXISTS finding_case_suggestions (
    id                BIGSERIAL PRIMARY KEY,
    action            TEXT NOT NULL DEFAULT 'merge' CHECK (action IN ('merge', 'detach')),
    finding_id        BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    other_finding_ids BIGINT[] NOT NULL DEFAULT '{}',
    target_case_id    BIGINT NULL REFERENCES finding_cases(id) ON DELETE CASCADE,
    proposed_group_kind TEXT NOT NULL DEFAULT '',
    relation_kind     TEXT NOT NULL DEFAULT 'same_root_cause',
    confidence        DOUBLE PRECISION NOT NULL DEFAULT 0,
    rationale         TEXT NOT NULL DEFAULT '',
    chain             JSONB NOT NULL DEFAULT '[]'::jsonb,
    source            TEXT NOT NULL DEFAULT 'rule' CHECK (source IN ('rule', 'ai')),
    model             TEXT NOT NULL DEFAULT '',
    prompt_version    TEXT NOT NULL DEFAULT '',
    input_digest      TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'accepted', 'rejected', 'expired')),
    decided_by        TEXT NOT NULL DEFAULT '',
    decided_at        TIMESTAMPTZ,
    decision_reason   TEXT NOT NULL DEFAULT '',
    result_case_id    BIGINT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_finding_case_suggestions_state ON finding_case_suggestions(state, created_at);
CREATE INDEX IF NOT EXISTS idx_finding_case_suggestions_pending
    ON finding_case_suggestions(action, target_case_id, finding_id) WHERE state = 'pending';

-- 8. Immutable report versions and on-demand translations.
CREATE TABLE IF NOT EXISTS finding_case_report_versions (
    id             BIGSERIAL PRIMARY KEY,
    case_id        BIGINT NOT NULL REFERENCES finding_cases(id) ON DELETE CASCADE,
    version        BIGINT NOT NULL,
    report         TEXT NOT NULL DEFAULT '',
    source_digest  TEXT NOT NULL DEFAULT '',
    source_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
    generator      TEXT NOT NULL DEFAULT 'manual-edit',
    model          TEXT NOT NULL DEFAULT '',
    prompt_version TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT '',
    note           TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (case_id, version)
);

CREATE OR REPLACE FUNCTION reject_finding_case_report_version_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finding_case_report_versions rows are immutable';
END;
$$;
DROP TRIGGER IF EXISTS trg_finding_case_report_versions_immutable ON finding_case_report_versions;
CREATE TRIGGER trg_finding_case_report_versions_immutable
    BEFORE UPDATE ON finding_case_report_versions
    FOR EACH ROW EXECUTE FUNCTION reject_finding_case_report_version_update();

CREATE TABLE IF NOT EXISTS finding_case_report_translations (
    version_id     BIGINT NOT NULL REFERENCES finding_case_report_versions(id) ON DELETE CASCADE,
    lang           TEXT NOT NULL,
    report_hash    TEXT NOT NULL DEFAULT '',
    body           TEXT NOT NULL DEFAULT '',
    generator      TEXT NOT NULL DEFAULT '',
    model          TEXT NOT NULL DEFAULT '',
    prompt_version TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (version_id, lang)
);

-- 9. Recompute queue (no FK on case_id: a dissolved/deleted case may leave a
--    harmless pending row that the worker simply consumes).
CREATE TABLE IF NOT EXISTS finding_case_recompute_queue (
    case_id      BIGINT PRIMARY KEY,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reason       TEXT NOT NULL DEFAULT ''
);

-- 10. Cache invalidation: every issue-facing table bumps data_versions.
DO $$
DECLARE t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'finding_cases', 'finding_case_members', 'finding_case_relations',
        'finding_case_blocks_global', 'finding_case_closures', 'finding_case_suggestions',
        'finding_case_report_versions', 'finding_case_report_translations'
    ] LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS trg_suncrow_data_version ON %I', t);
        EXECUTE format(
            'CREATE TRIGGER trg_suncrow_data_version AFTER INSERT OR UPDATE OR DELETE ON %I '
            'FOR EACH STATEMENT EXECUTE FUNCTION bump_data_version()', t);
    END LOOP;
END $$;

-- 11. Recompute triggers: direct writes to findings / retests / asset refs and
--     membership or relation deletions enqueue the affected case.
CREATE OR REPLACE FUNCTION enqueue_finding_case_recompute_for_finding() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finding_case_recompute_queue(case_id, requested_at, reason)
    SELECT m.case_id, now(), TG_ARGV[0]
    FROM finding_case_members m
    WHERE m.finding_id = COALESCE(NEW.id, OLD.id)
    ON CONFLICT (case_id) DO UPDATE SET requested_at = now(), reason = EXCLUDED.reason;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION enqueue_finding_case_recompute_for_retest() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finding_case_recompute_queue(case_id, requested_at, reason)
    SELECT m.case_id, now(), 'retest_changed'
    FROM finding_case_members m
    WHERE m.finding_id = COALESCE(NEW.finding_id, OLD.finding_id)
    ON CONFLICT (case_id) DO UPDATE SET requested_at = now(), reason = EXCLUDED.reason;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION enqueue_finding_case_recompute_for_asset_ref() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finding_case_recompute_queue(case_id, requested_at, reason)
    SELECT m.case_id, now(), 'asset_ref_changed'
    FROM finding_case_members m
    WHERE m.finding_id = COALESCE(NEW.finding_id, OLD.finding_id)
    ON CONFLICT (case_id) DO UPDATE SET requested_at = now(), reason = EXCLUDED.reason;
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS trg_finding_case_recompute_findings ON findings;
CREATE TRIGGER trg_finding_case_recompute_findings
    AFTER UPDATE ON findings
    FOR EACH ROW
    WHEN (
        OLD.status IS DISTINCT FROM NEW.status OR
        OLD.severity IS DISTINCT FROM NEW.severity OR
        OLD.verification_status IS DISTINCT FROM NEW.verification_status OR
        OLD.verification_note IS DISTINCT FROM NEW.verification_note OR
        OLD.poe_level IS DISTINCT FROM NEW.poe_level OR
        OLD.summary IS DISTINCT FROM NEW.summary OR
        OLD.evidence IS DISTINCT FROM NEW.evidence OR
        OLD.report IS DISTINCT FROM NEW.report OR
        OLD.evidence_version IS DISTINCT FROM NEW.evidence_version OR
        OLD.report_evidence_version IS DISTINCT FROM NEW.report_evidence_version OR
        OLD.counterevidence IS DISTINCT FROM NEW.counterevidence OR
        OLD.confidence_rationale IS DISTINCT FROM NEW.confidence_rationale OR
        OLD.task_id IS DISTINCT FROM NEW.task_id OR
        OLD.duplicate_of IS DISTINCT FROM NEW.duplicate_of OR
        OLD.dedup_bypass IS DISTINCT FROM NEW.dedup_bypass
    )
    EXECUTE FUNCTION enqueue_finding_case_recompute_for_finding('finding_changed');

DROP TRIGGER IF EXISTS trg_finding_case_recompute_retests ON finding_retests;
CREATE TRIGGER trg_finding_case_recompute_retests
    AFTER INSERT OR UPDATE OR DELETE ON finding_retests
    FOR EACH ROW EXECUTE FUNCTION enqueue_finding_case_recompute_for_retest();

DROP TRIGGER IF EXISTS trg_finding_case_recompute_asset_refs ON finding_asset_refs;
CREATE TRIGGER trg_finding_case_recompute_asset_refs
    AFTER INSERT OR DELETE ON finding_asset_refs
    FOR EACH ROW EXECUTE FUNCTION enqueue_finding_case_recompute_for_asset_ref();

CREATE OR REPLACE FUNCTION enqueue_finding_case_recompute_for_member() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finding_case_recompute_queue(case_id, requested_at, reason)
    VALUES (OLD.case_id, now(), 'member_deleted')
    ON CONFLICT (case_id) DO UPDATE SET requested_at = now(), reason = EXCLUDED.reason;
    RETURN NULL;
END;
$$;
DROP TRIGGER IF EXISTS trg_finding_case_recompute_members ON finding_case_members;
CREATE TRIGGER trg_finding_case_recompute_members
    AFTER DELETE ON finding_case_members
    FOR EACH ROW EXECUTE FUNCTION enqueue_finding_case_recompute_for_member();

CREATE OR REPLACE FUNCTION enqueue_finding_case_recompute_for_relation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finding_case_recompute_queue(case_id, requested_at, reason)
    VALUES (OLD.case_id, now(), 'relation_deleted')
    ON CONFLICT (case_id) DO UPDATE SET requested_at = now(), reason = EXCLUDED.reason;
    RETURN NULL;
END;
$$;
DROP TRIGGER IF EXISTS trg_finding_case_recompute_relations ON finding_case_relations;
CREATE TRIGGER trg_finding_case_recompute_relations
    AFTER DELETE ON finding_case_relations
    FOR EACH ROW EXECUTE FUNCTION enqueue_finding_case_recompute_for_relation();

-- 12. Backfill 1: legacy task-scoped cases get star-shaped legacy_manual edges
--     anchored at their smallest member id (active cases with >= 2 members).
INSERT INTO finding_case_relations(case_id, finding_a, finding_b, relation_kind, source, rationale, created_by)
SELECT c.id, anchor.anchor_id, m.finding_id, 'legacy_manual', 'legacy', '历史任务内归并', 'migration'
FROM finding_cases c
JOIN LATERAL (
    SELECT min(finding_id) AS anchor_id FROM finding_case_members WHERE case_id = c.id
) anchor ON anchor.anchor_id IS NOT NULL
JOIN finding_case_members m ON m.case_id = c.id AND m.finding_id <> anchor.anchor_id
WHERE c.state = 'active'
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING;

-- 13. Backfill 2: legacy report -> immutable version row. Keep the old
--     report_version value so optimistic locks stay monotonic. Empty reports
--     get no version row and report_version = 0 ("no version").
INSERT INTO finding_case_report_versions(case_id, version, report, generator, created_by, note)
SELECT c.id, GREATEST(c.report_version, 1), c.report, 'manual-edit', c.created_by, 'migrated from legacy finding_cases.report'
FROM finding_cases c
WHERE COALESCE(c.report, '') <> ''
ON CONFLICT (case_id, version) DO NOTHING;

UPDATE finding_cases c
SET report_mode = 'manual',
    report_status = 'ready',
    report_dirty = TRUE,
    report_generated_by = 'manual-edit'
WHERE COALESCE(c.report, '') <> '';

UPDATE finding_cases c
SET report_status = 'none', report_version = 0
WHERE COALESCE(c.report, '') = '' AND NOT EXISTS (
    SELECT 1 FROM finding_case_report_versions v WHERE v.case_id = c.id
);

-- 14. Backfill 3: refresh the derived counters for all active cases.
UPDATE finding_cases c
SET member_count = s.member_count,
    effective_member_count = s.effective_member_count,
    first_seen_at = s.first_seen_at,
    last_seen_at = s.last_seen_at,
    recomputed_at = now()
FROM (
    SELECT m.case_id,
           count(*)::int AS member_count,
           count(*) FILTER (WHERE LOWER(COALESCE(f.status, 'pending')) NOT IN ('false_positive', 'ignored', 'duplicate'))::int AS effective_member_count,
           min(f.created_at) AS first_seen_at,
           max(f.created_at) AS last_seen_at
    FROM finding_case_members m
    JOIN findings f ON f.id = m.finding_id
    GROUP BY m.case_id
) s
WHERE s.case_id = c.id;

CREATE INDEX IF NOT EXISTS idx_finding_cases_state_last_seen ON finding_cases(state, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_finding_case_reviews_finding_ref ON finding_case_reviews(case_id, finding_ref);
