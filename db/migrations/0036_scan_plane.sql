-- Native scan plane.
--
-- This is the schema contract for scan scheduling and execution. It is kept
-- separate from asset enrichment: web_server/cdn/jarm/tags/tls belong to a
-- later migration, and scan artifacts are not added here either.
--
-- A scan job is the shared execution model for manual and scheduled scans.
-- Schedules only decide when a job is created; steps and work items are the
-- durable, lease-based execution queue.

CREATE TABLE IF NOT EXISTS scan_profiles (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    version         INTEGER NOT NULL DEFAULT 1,
    description     TEXT NOT NULL DEFAULT '',
    definition      JSONB NOT NULL,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (name, version),
    CHECK (version > 0)
);

CREATE TABLE IF NOT EXISTS scan_schedules (
    id                    BIGSERIAL PRIMARY KEY,
    name                  TEXT NOT NULL,
    profile_id            BIGINT NOT NULL REFERENCES scan_profiles(id) ON DELETE RESTRICT,
    company_id            BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    scope                 JSONB NOT NULL DEFAULT '{}',
    node_placement        TEXT NOT NULL DEFAULT 'local_only'
                          CHECK (node_placement IN ('local_only','local_first','auto','pinned')),
    pinned_node_id        BIGINT,
    allow_remote_overflow BOOLEAN NOT NULL DEFAULT false,
    cron_expr             TEXT NOT NULL,
    timezone              TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    enabled               BOOLEAN NOT NULL DEFAULT true,
    next_run_at           TIMESTAMPTZ,
    last_run_at           TIMESTAMPTZ,
    grace_seconds         INTEGER NOT NULL DEFAULT 120
                          CHECK (grace_seconds >= 0),
    missed_policy         TEXT NOT NULL DEFAULT 'skip'
                          CHECK (missed_policy IN ('skip','catch_up_once')),
    overlap_policy        TEXT NOT NULL DEFAULT 'skip'
                          CHECK (overlap_policy IN ('skip','queue_one')),
    max_runtime_seconds   INTEGER NOT NULL DEFAULT 0
                          CHECK (max_runtime_seconds >= 0),
    created_by            TEXT NOT NULL DEFAULT '',
    updated_by            TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at            TIMESTAMPTZ,
    CHECK ((node_placement = 'pinned') = (pinned_node_id IS NOT NULL)),
    CHECK (allow_remote_overflow = false OR node_placement = 'local_first')
);

CREATE INDEX IF NOT EXISTS idx_scan_schedules_due
    ON scan_schedules (next_run_at)
    WHERE enabled AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_scan_schedules_company
    ON scan_schedules (company_id, created_at DESC)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS scan_jobs (
    id                    BIGSERIAL PRIMARY KEY,
    task_id               BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    company_id            BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    name                  TEXT NOT NULL,
    profile_id            BIGINT REFERENCES scan_profiles(id) ON DELETE SET NULL,
    status                TEXT NOT NULL DEFAULT 'draft'
                          CHECK (status IN ('draft','queued','running','paused','cancelling','cancelled','completed','partial','failed')),
    origin                TEXT NOT NULL DEFAULT 'manual'
                          CHECK (origin IN ('manual','schedule')),
    target_source         TEXT NOT NULL DEFAULT 'manual'
                          CHECK (target_source IN ('manual','asset_library','fofa','scopesentry','ai')),
    target_source_ref     JSONB NOT NULL DEFAULT '{}',
    schedule_id           BIGINT REFERENCES scan_schedules(id) ON DELETE SET NULL,
    scheduled_for         TIMESTAMPTZ,
    scope_snapshot        JSONB NOT NULL DEFAULT '{}',
    node_placement        TEXT NOT NULL DEFAULT 'local_only'
                          CHECK (node_placement IN ('local_only','local_first','auto','pinned')),
    pinned_node_id        BIGINT,
    allow_remote_overflow BOOLEAN NOT NULL DEFAULT false,
    options               JSONB NOT NULL DEFAULT '{}',
    created_by            TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at            TIMESTAMPTZ,
    finished_at           TIMESTAMPTZ,
    error                 TEXT NOT NULL DEFAULT '',
    CHECK (origin = 'manual' OR (schedule_id IS NOT NULL AND scheduled_for IS NOT NULL)),
    CHECK ((node_placement = 'pinned') = (pinned_node_id IS NOT NULL)),
    CHECK (allow_remote_overflow = false OR node_placement = 'local_first')
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_job_schedule_slot
    ON scan_jobs (schedule_id, scheduled_for)
    WHERE schedule_id IS NOT NULL AND scheduled_for IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_scan_jobs_created
    ON scan_jobs (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_scan_jobs_status
    ON scan_jobs (status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_scan_jobs_company
    ON scan_jobs (company_id, created_at DESC)
    WHERE company_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_scan_jobs_task
    ON scan_jobs (task_id, created_at DESC)
    WHERE task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_scan_jobs_schedule
    ON scan_jobs (schedule_id, scheduled_for DESC)
    WHERE schedule_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS scan_schedule_runs (
    id            BIGSERIAL PRIMARY KEY,
    schedule_id   BIGINT NOT NULL REFERENCES scan_schedules(id) ON DELETE CASCADE,
    scheduled_for TIMESTAMPTZ NOT NULL,
    state         TEXT NOT NULL
                  CHECK (state IN ('fired','skipped_overlap','skipped_missed','blocked_scope','failed')),
    job_id        BIGINT REFERENCES scan_jobs(id) ON DELETE SET NULL,
    reason        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (schedule_id, scheduled_for)
);

CREATE INDEX IF NOT EXISTS idx_scan_schedule_runs_schedule
    ON scan_schedule_runs (schedule_id, scheduled_for DESC);

CREATE TABLE IF NOT EXISTS scan_steps (
    id          BIGSERIAL PRIMARY KEY,
    job_id      BIGINT NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    stage       TEXT NOT NULL,
    ordinal     INTEGER NOT NULL,
    state       TEXT NOT NULL DEFAULT 'pending'
                CHECK (state IN ('pending','ready','running','done','failed','skipped')),
    depends_on  BIGINT[] NOT NULL DEFAULT '{}',
    config      JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (job_id, ordinal)
);

CREATE INDEX IF NOT EXISTS idx_scan_steps_job
    ON scan_steps (job_id, ordinal);

CREATE TABLE IF NOT EXISTS scan_work_items (
    id                BIGSERIAL PRIMARY KEY,
    job_id            BIGINT NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    step_id           BIGINT NOT NULL REFERENCES scan_steps(id) ON DELETE CASCADE,
    engine            TEXT NOT NULL,
    input_key         TEXT NOT NULL,
    inputs            JSONB NOT NULL DEFAULT '{}',
    params            JSONB NOT NULL DEFAULT '{}',
    state             TEXT NOT NULL DEFAULT 'pending'
                      CHECK (state IN ('pending','leased','running','succeeded','failed','expired','cancelled')),
    priority          INTEGER NOT NULL DEFAULT 0,
    attempt           INTEGER NOT NULL DEFAULT 0,
    max_attempts      INTEGER NOT NULL DEFAULT 3
                      CHECK (max_attempts > 0),
    not_before        TIMESTAMPTZ,
    lease_node_id     BIGINT,
    lease_instance_id TEXT NOT NULL DEFAULT '',
    lease_epoch       BIGINT NOT NULL DEFAULT 0
                      CHECK (lease_epoch >= 0),
    lease_expires_at  TIMESTAMPTZ,
    heartbeat_at      TIMESTAMPTZ,
    result_summary    JSONB NOT NULL DEFAULT '{}',
    error             TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (job_id, step_id, engine, input_key)
);

CREATE INDEX IF NOT EXISTS idx_scan_work_claim
    ON scan_work_items (state, not_before, priority DESC, id)
    WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_scan_work_lease
    ON scan_work_items (lease_expires_at)
    WHERE state IN ('leased', 'running');
CREATE INDEX IF NOT EXISTS idx_scan_work_job
    ON scan_work_items (job_id, state, id);

CREATE TABLE IF NOT EXISTS scan_nodes (
    id                BIGSERIAL PRIMARY KEY,
    name              TEXT NOT NULL UNIQUE,
    kind              TEXT NOT NULL DEFAULT 'remote'
                      CHECK (kind IN ('local','remote')),
    managed_by        TEXT NOT NULL DEFAULT 'token'
                      CHECK (managed_by IN ('builtin','token')),
    deletable         BOOLEAN NOT NULL DEFAULT true,
    desired_state     TEXT NOT NULL DEFAULT 'active'
                      CHECK (desired_state IN ('active','draining','maintenance','disabled')),
    status            TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','online','degraded','offline')),
    instance_id       TEXT NOT NULL DEFAULT '',
    priority          INTEGER NOT NULL DEFAULT 100,
    token_hash        TEXT NOT NULL,
    token_revoked_at  TIMESTAMPTZ,
    capabilities      JSONB NOT NULL DEFAULT '{}',
    max_concurrency   INTEGER NOT NULL DEFAULT 1
                      CHECK (max_concurrency > 0),
    labels            JSONB NOT NULL DEFAULT '{}',
    version           TEXT NOT NULL DEFAULT '',
    registered_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_heartbeat    TIMESTAMPTZ,
    last_error        TEXT NOT NULL DEFAULT '',
    last_error_at     TIMESTAMPTZ,
    disabled_at       TIMESTAMPTZ,
    drained_at        TIMESTAMPTZ,
    deleted_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (kind = 'local' AND managed_by = 'builtin' AND deletable = false)
        OR (kind = 'remote' AND managed_by = 'token')
    ),
    CHECK (kind = 'remote' OR deleted_at IS NULL)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_nodes_local
    ON scan_nodes (kind)
    WHERE kind = 'local';
CREATE INDEX IF NOT EXISTS idx_scan_nodes_status
    ON scan_nodes (status, priority, id);

-- These constraints are added after scan_nodes exists. The DO blocks keep the
-- migration re-runnable: older upgrade tests delete later schema_migrations
-- rows and replay migrations over an already-upgraded schema.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_scan_jobs_pinned_node') THEN
        ALTER TABLE scan_jobs
            ADD CONSTRAINT fk_scan_jobs_pinned_node
            FOREIGN KEY (pinned_node_id) REFERENCES scan_nodes(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_scan_schedules_pinned_node') THEN
        ALTER TABLE scan_schedules
            ADD CONSTRAINT fk_scan_schedules_pinned_node
            FOREIGN KEY (pinned_node_id) REFERENCES scan_nodes(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_scan_work_lease_node') THEN
        ALTER TABLE scan_work_items
            ADD CONSTRAINT fk_scan_work_lease_node
            FOREIGN KEY (lease_node_id) REFERENCES scan_nodes(id) ON DELETE SET NULL;
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS scan_node_events (
    id          BIGSERIAL PRIMARY KEY,
    node_id     BIGINT NOT NULL REFERENCES scan_nodes(id) ON DELETE CASCADE,
    event       TEXT NOT NULL
                CHECK (event IN (
                    'registered','heartbeat_timeout','recovered','self_fenced','instance_superseded',
                    'drain_started','drained','maintenance_started','maintenance_finished',
                    'disabled','enabled','lease_expired','orphan_cleaned',
                    'stale_result_rejected','token_rotated','decommissioned'
                )),
    reason      TEXT NOT NULL DEFAULT '',
    payload     JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_scan_node_events_node_time
    ON scan_node_events (node_id, created_at DESC);

CREATE TABLE IF NOT EXISTS scan_node_registration_tokens (
    id          BIGSERIAL PRIMARY KEY,
    token_hash  TEXT NOT NULL UNIQUE,
    name_hint   TEXT NOT NULL DEFAULT '',
    labels      JSONB NOT NULL DEFAULT '{}',
    max_uses    INTEGER NOT NULL DEFAULT 1
                CHECK (max_uses > 0),
    used_count  INTEGER NOT NULL DEFAULT 0
                CHECK (used_count >= 0),
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    -- Audit reference only. Older upgrade tests drop and recreate users while
    -- replaying 0029, so a hard FK here would make that upgrade path fail.
    created_by  BIGINT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (used_count <= max_uses)
);

CREATE TABLE IF NOT EXISTS scan_engine_packs (
    id              BIGSERIAL PRIMARY KEY,
    engine          TEXT NOT NULL,
    version         TEXT NOT NULL,
    image           TEXT NOT NULL,
    image_digest    TEXT NOT NULL,
    input_schema    JSONB NOT NULL DEFAULT '{}',
    output_schema   JSONB NOT NULL DEFAULT '{}',
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (engine, version, image_digest)
);

CREATE INDEX IF NOT EXISTS idx_scan_engine_packs_engine
    ON scan_engine_packs (engine, enabled);

CREATE TABLE IF NOT EXISTS scan_runs (
    id                BIGSERIAL PRIMARY KEY,
    work_item_id      BIGINT NOT NULL REFERENCES scan_work_items(id) ON DELETE CASCADE,
    node_id           BIGINT REFERENCES scan_nodes(id) ON DELETE SET NULL,
    node_instance_id  TEXT NOT NULL DEFAULT '',
    lease_epoch       BIGINT NOT NULL DEFAULT 0
                      CHECK (lease_epoch >= 0),
    egress_label      TEXT NOT NULL DEFAULT '',
    engine            TEXT NOT NULL,
    engine_version    TEXT NOT NULL DEFAULT '',
    image_digest      TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'running'
                      CHECK (status IN ('running','succeeded','failed','lost','cancelled')),
    exit_code         INTEGER,
    started_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at       TIMESTAMPTZ,
    lost_at           TIMESTAMPTZ,
    stats             JSONB NOT NULL DEFAULT '{}',
    artifact_uri      TEXT NOT NULL DEFAULT '',
    error             TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_runs_active_work_item
    ON scan_runs (work_item_id)
    WHERE status = 'running';
CREATE INDEX IF NOT EXISTS idx_scan_runs_work_item
    ON scan_runs (work_item_id, started_at DESC);

CREATE TABLE IF NOT EXISTS scan_observations (
    id              BIGSERIAL PRIMARY KEY,
    job_id          BIGINT NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    run_id          BIGINT NOT NULL REFERENCES scan_runs(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL,
    asset_key       TEXT NOT NULL,
    observed_at     TIMESTAMPTZ NOT NULL,
    data            JSONB NOT NULL DEFAULT '{}',
    record_hash     TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (job_id, run_id, record_hash)
);

CREATE INDEX IF NOT EXISTS idx_scan_observations_job
    ON scan_observations (job_id, observed_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS scan_candidates (
    id              BIGSERIAL PRIMARY KEY,
    job_id          BIGINT NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    run_id          BIGINT NOT NULL REFERENCES scan_runs(id) ON DELETE CASCADE,
    observation_id  BIGINT REFERENCES scan_observations(id) ON DELETE SET NULL,
    finding_id      BIGINT REFERENCES findings(id) ON DELETE SET NULL,
    engine          TEXT NOT NULL,
    severity        TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL DEFAULT '',
    asset_key       TEXT NOT NULL,
    state           TEXT NOT NULL DEFAULT 'new'
                    CHECK (state IN ('new','triaged','verifying','confirmed','rejected')),
    data            JSONB NOT NULL DEFAULT '{}',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_scan_candidates_job
    ON scan_candidates (job_id, state, id DESC);
