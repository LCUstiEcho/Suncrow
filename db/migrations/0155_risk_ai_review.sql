-- Risk review AI assistance: deterministic rule suggestions, read-only AI
-- suggestions, controlled verification requests and their audit trail.
-- Suggestions are a fourth axis: nothing here changes the human triage state
-- or the evidence/exploitability axes on its own.

CREATE TABLE IF NOT EXISTS risk_review_suggestions (
    id                  BIGSERIAL PRIMARY KEY,
    match_id            BIGINT NOT NULL REFERENCES risk_intel_matches(id) ON DELETE CASCADE,
    cve_id              TEXT NOT NULL,
    asset_ref_id        BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    match_revision      BIGINT NOT NULL,
    facts_digest        TEXT NOT NULL,
    source              TEXT NOT NULL CHECK (source IN ('rule', 'ai')),
    rule_id             TEXT NOT NULL DEFAULT '',
    ruleset_version     TEXT NOT NULL DEFAULT '',
    prompt_version      TEXT NOT NULL DEFAULT '',
    model_profile_id    BIGINT REFERENCES llm_profiles(id) ON DELETE SET NULL,
    verdict             TEXT NOT NULL CHECK (verdict IN (
                            'likely_affected', 'needs_verification',
                            'likely_not_applicable', 'already_covered')),
    confidence          TEXT NOT NULL DEFAULT 'medium'
                        CHECK (confidence IN ('low', 'medium', 'high')),
    recommended_action  TEXT NOT NULL DEFAULT 'none'
                        CHECK (recommended_action IN ('verify', 'close', 'ignore', 'link_finding', 'none')),
    reason_code         TEXT NOT NULL DEFAULT '',
    reason              TEXT NOT NULL DEFAULT '',
    missing_evidence    JSONB NOT NULL DEFAULT '[]',
    citations           JSONB NOT NULL DEFAULT '[]',
    verification_plan   JSONB,
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'accepted', 'dismissed', 'superseded')),
    decided_by          BIGINT REFERENCES users(id) ON DELETE SET NULL,
    decided_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (reason <> '' OR reason_code <> ''),
    CHECK (status NOT IN ('accepted', 'dismissed') OR decided_at IS NOT NULL),
    CONSTRAINT ck_risk_review_suggestion_source CHECK (
        (source = 'rule' AND rule_id <> '' AND ruleset_version <> '' AND reason_code <> '' AND prompt_version = '')
        OR
        (source = 'ai' AND prompt_version <> '' AND rule_id = '' AND ruleset_version = '' AND reason_code = '')
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_review_suggestions_active
    ON risk_review_suggestions(match_id, source) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_risk_review_suggestions_match
    ON risk_review_suggestions(match_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_risk_review_suggestions_status
    ON risk_review_suggestions(status, source);

CREATE TABLE IF NOT EXISTS risk_review_runs (
    id                  BIGSERIAL PRIMARY KEY,
    company_id          BIGINT,
    trigger             TEXT NOT NULL CHECK (trigger IN ('auto', 'manual', 'retry')),
    mode                TEXT NOT NULL CHECK (mode IN ('pending', 'ids')),
    status              TEXT NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled')),
    requested_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    match_ids           BIGINT[] NOT NULL DEFAULT '{}',
    language            TEXT NOT NULL DEFAULT '',
    ruleset_version     TEXT NOT NULL DEFAULT '',
    prompt_version      TEXT NOT NULL DEFAULT '',
    model_profile_id    BIGINT REFERENCES llm_profiles(id) ON DELETE SET NULL,
    retry_of            BIGINT REFERENCES risk_review_runs(id) ON DELETE SET NULL,
    idempotency_key     TEXT NOT NULL DEFAULT '',
    limit_count         INT NOT NULL DEFAULT 0,
    total               INT NOT NULL DEFAULT 0,
    suggested           INT NOT NULL DEFAULT 0,
    skipped             INT NOT NULL DEFAULT 0,
    rejected            INT NOT NULL DEFAULT 0,
    reject_counts       JSONB NOT NULL DEFAULT '{}',
    failed              INT NOT NULL DEFAULT 0,
    item_outcomes       JSONB NOT NULL DEFAULT '{}',
    token_usage         JSONB NOT NULL DEFAULT '{}',
    error_code          TEXT NOT NULL DEFAULT '',
    error               TEXT NOT NULL DEFAULT '',
    lease_expires_at    TIMESTAMPTZ,
    cancel_requested_at TIMESTAMPTZ,
    cancelled_at        TIMESTAMPTZ,
    cancelled_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at          TIMESTAMPTZ,
    finished_at         TIMESTAMPTZ,
    CHECK (mode <> 'ids' OR cardinality(match_ids) BETWEEN 1 AND 200),
    CHECK (mode <> 'pending' OR cardinality(match_ids) = 0),
    CHECK (retry_of IS NULL OR retry_of <> id)
);

CREATE INDEX IF NOT EXISTS idx_risk_review_runs_status
    ON risk_review_runs(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_risk_review_runs_company
    ON risk_review_runs(company_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_review_runs_idempotency
    ON risk_review_runs(requested_by, idempotency_key) WHERE idempotency_key <> '';

CREATE TABLE IF NOT EXISTS risk_verification_requests (
    id                  BIGSERIAL PRIMARY KEY,
    match_id            BIGINT NOT NULL REFERENCES risk_intel_matches(id) ON DELETE CASCADE,
    asset_ref_id        BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    company_id          BIGINT,
    suggestion_id       BIGINT REFERENCES risk_review_suggestions(id) ON DELETE SET NULL,
    requested_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    idempotency_key     TEXT NOT NULL DEFAULT '',
    mode                TEXT NOT NULL DEFAULT 'detect_only'
                        CHECK (mode IN ('detect_only', 'template_scan')),
    checks              JSONB NOT NULL DEFAULT '[]',
    status              TEXT NOT NULL DEFAULT 'queued'
                        CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled')),
    task_id             BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    observation_id      BIGINT REFERENCES asset_observations(id) ON DELETE SET NULL,
    retest_id           BIGINT REFERENCES finding_retests(id) ON DELETE SET NULL,
    result              TEXT NOT NULL DEFAULT ''
                        CHECK (result IN ('', 'confirmed', 'not_reproduced', 'inconclusive')),
    confirmation_level  TEXT NOT NULL DEFAULT ''
                        CHECK (confirmation_level IN ('', 'present', 'exploited')),
    conclusion_note     TEXT NOT NULL DEFAULT '',
    error_code          TEXT NOT NULL DEFAULT '',
    error               TEXT NOT NULL DEFAULT '',
    deadline_at         TIMESTAMPTZ,
    cancel_requested_at TIMESTAMPTZ,
    cancelled_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at          TIMESTAMPTZ,
    finished_at         TIMESTAMPTZ,
    CHECK ((result = 'confirmed') = (confirmation_level <> '')),
    CHECK (status <> 'completed' OR result <> '')
);

CREATE INDEX IF NOT EXISTS idx_risk_verification_match
    ON risk_verification_requests(match_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_verification_active
    ON risk_verification_requests(match_id) WHERE status IN ('queued', 'running');
CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_verification_idempotency
    ON risk_verification_requests(requested_by, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_risk_verification_deadline
    ON risk_verification_requests(deadline_at) WHERE status IN ('queued', 'running');

CREATE TABLE IF NOT EXISTS risk_review_daily_usage (
    day         DATE NOT NULL,
    company_id  BIGINT NOT NULL DEFAULT 0,
    calls_used  INT NOT NULL DEFAULT 0,
    tokens_used BIGINT NOT NULL DEFAULT 0,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (day, company_id)
);

ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS triage_source TEXT NOT NULL DEFAULT ''
    CHECK (triage_source IN ('', 'human', 'rule'));
ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS triage_rule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS triage_rule_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS review_facts_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE risk_intel_matches
    ADD COLUMN IF NOT EXISTS review_facts_synced_at TIMESTAMPTZ;

ALTER TABLE risk_intel_match_events
    ADD COLUMN IF NOT EXISTS actor_kind TEXT NOT NULL DEFAULT 'user'
    CHECK (actor_kind IN ('user', 'rule', 'ai', 'agent', 'system'));
ALTER TABLE risk_intel_match_events
    ADD COLUMN IF NOT EXISTS suggestion_id BIGINT
    REFERENCES risk_review_suggestions(id) ON DELETE SET NULL;
ALTER TABLE risk_intel_match_events
    ADD COLUMN IF NOT EXISTS task_id BIGINT
    REFERENCES tasks(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_risk_match_events_suggestion
    ON risk_intel_match_events(suggestion_id) WHERE suggestion_id IS NOT NULL;

-- Restricted read-only verification tasks are an internal task mode; they never
-- start the planner/worker LLM loops.
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS ck_tasks_task_mode;
ALTER TABLE tasks ADD CONSTRAINT ck_tasks_task_mode
    CHECK (task_mode IN ('goal', 'coverage', 'triage', 'risk_verify'));

UPDATE risk_intel_matches
SET triage_source = 'human'
WHERE triage_source = ''
  AND (triage_updated_by IS NOT NULL OR triage_state <> 'pending_review');
