-- Remote proxy nodes (runner link foundation).
--
-- A runner is an outbound-only agent installed in a target company network.
-- execution_mode separates execution workers from tunnel-only egress nodes;
-- the UI calls these "execution nodes" and "egress nodes".

CREATE TABLE IF NOT EXISTS runners (
    id                UUID PRIMARY KEY,
    name              TEXT NOT NULL,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    labels            JSONB NOT NULL DEFAULT '{}'::jsonb,
    status            TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending','approved','online','draining','offline','revoked')),
    desired_state     TEXT NOT NULL DEFAULT 'active'
                        CHECK (desired_state IN ('active','draining','revoked')),
    version           TEXT,
    platform          TEXT NOT NULL DEFAULT '',
    build_channel     TEXT NOT NULL DEFAULT 'modern'
                        CHECK (build_channel IN ('modern','legacy')),
    os_build          TEXT NOT NULL DEFAULT '',
    execution_mode    TEXT NOT NULL DEFAULT 'worker'
                        CHECK (execution_mode IN ('worker','tunnel')),
    backend           TEXT NOT NULL DEFAULT ''
                        CHECK (backend IN ('','docker','kubernetes')),
    capabilities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    capacity          INT NOT NULL DEFAULT 1 CHECK (capacity BETWEEN 1 AND 64),
    cert_fingerprint  TEXT,
    cert_serial       TEXT,
    cert_not_after    TIMESTAMPTZ,
    secret_public_key TEXT NOT NULL DEFAULT '',
    last_epoch        BIGINT NOT NULL DEFAULT 0 CHECK (last_epoch >= 0),
    control_seq       BIGINT NOT NULL DEFAULT 0 CHECK (control_seq >= 0),
    drain_reason      TEXT NOT NULL DEFAULT '',
    revoked_reason    TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    last_error        TEXT NOT NULL DEFAULT '',
    last_error_at     TIMESTAMPTZ,
    last_seen_at      TIMESTAMPTZ,
    enrolled_at       TIMESTAMPTZ,
    approved_at       TIMESTAMPTZ,
    revoked_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT runners_legacy_tunnel_ck
        CHECK (build_channel = 'modern' OR execution_mode = 'tunnel'),
    CONSTRAINT runners_tunnel_backend_ck
        CHECK (execution_mode <> 'tunnel' OR backend = ''),
    CONSTRAINT runners_worker_backend_ck
        CHECK (execution_mode <> 'worker' OR backend IN ('','docker','kubernetes'))
);

CREATE UNIQUE INDEX IF NOT EXISTS runners_company_name_uq
    ON runners (company_id, lower(name));
CREATE INDEX IF NOT EXISTS idx_runners_company_status
    ON runners (company_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_runners_status_heartbeat
    ON runners (status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_runners_cert_expiry
    ON runners (cert_not_after)
    WHERE status <> 'revoked' AND cert_not_after IS NOT NULL;

DROP TRIGGER IF EXISTS trg_runners_upd ON runners;
CREATE TRIGGER trg_runners_upd BEFORE UPDATE ON runners
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE IF NOT EXISTS runner_enrollments (
    id          BIGSERIAL PRIMARY KEY,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    token_hash  TEXT NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    used_from   TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_runner_enrollments_runner
    ON runner_enrollments (runner_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_runner_enrollments_open
    ON runner_enrollments (expires_at)
    WHERE used_at IS NULL;

CREATE TABLE IF NOT EXISTS runner_certificates (
    serial       TEXT PRIMARY KEY,
    runner_id    UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    fingerprint  TEXT NOT NULL,
    not_before   TIMESTAMPTZ NOT NULL,
    not_after    TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_runner_certificates_runner
    ON runner_certificates (runner_id, not_after DESC);
CREATE INDEX IF NOT EXISTS idx_runner_certificates_expiry
    ON runner_certificates (not_after)
    WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS runner_reachability (
    runner_id        UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    kind             TEXT NOT NULL CHECK (kind IN ('cidr','domain')),
    value            TEXT NOT NULL,
    cidr             CIDR,
    resolved_ips     INET[] NOT NULL DEFAULT '{}',
    source           TEXT NOT NULL CHECK (source IN ('reported','declared','probe')),
    port             INT NOT NULL DEFAULT 0 CHECK (port BETWEEN 0 AND 65535),
    last_verified_at TIMESTAMPTZ,
    latency_ms       INT,
    detail           JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (runner_id, kind, value, source, port),
    CONSTRAINT runner_reachability_shape_ck CHECK (
        (kind = 'cidr' AND cidr IS NOT NULL AND value = cidr::text AND port = 0)
        OR (kind = 'domain' AND cidr IS NULL AND source = 'probe' AND port BETWEEN 1 AND 65535)
    )
);
CREATE INDEX IF NOT EXISTS idx_runner_reachability_cidr
    ON runner_reachability USING GIST (cidr inet_ops)
    WHERE kind = 'cidr';
CREATE INDEX IF NOT EXISTS idx_runner_reachability_domain
    ON runner_reachability (runner_id, value, port, last_verified_at DESC)
    WHERE kind = 'domain';

CREATE TABLE IF NOT EXISTS runner_quotas (
    runner_id             UUID PRIMARY KEY REFERENCES runners(id) ON DELETE CASCADE,
    max_tasks             INT CHECK (max_tasks >= 1),
    max_proxy_streams     INT CHECK (max_proxy_streams >= 1),
    max_streams_per_task  INT NOT NULL DEFAULT 16
                              CHECK (max_streams_per_task BETWEEN 1 AND 64),
    max_cpu_millis        INT CHECK (max_cpu_millis >= 0),
    max_memory_bytes      BIGINT CHECK (max_memory_bytes >= 0),
    max_disk_bytes        BIGINT CHECK (max_disk_bytes >= 0),
    max_network_mbps      INT CHECK (max_network_mbps >= 0)
);

CREATE TABLE IF NOT EXISTS runner_control_outbox (
    id          BIGSERIAL PRIMARY KEY,
    runner_id   UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    seq         BIGINT NOT NULL CHECK (seq > 0),
    kind        TEXT NOT NULL,
    payload     JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    acked_at    TIMESTAMPTZ,
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT now() + interval '7 days',
    UNIQUE (runner_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_runner_control_pending
    ON runner_control_outbox (runner_id, seq)
    WHERE acked_at IS NULL;

-- Operator-visible audit stream. server_logs is runtime logging, not an audit
-- trail. Access audits and lifecycle audits share this table and are separated
-- by their action prefix.
CREATE TABLE IF NOT EXISTS audit_events (
    id          BIGSERIAL PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_type  TEXT NOT NULL CHECK (actor_type IN ('user','agent','system')),
    actor_id    TEXT NOT NULL DEFAULT '',
    company_id  BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    runner_id   UUID REFERENCES runners(id) ON DELETE SET NULL,
    task_id     BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    action      TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    before      JSONB,
    after       JSONB,
    request_id  TEXT NOT NULL DEFAULT '',
    remote_addr TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_events_time
    ON audit_events (occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_company
    ON audit_events (company_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_runner
    ON audit_events (runner_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_task
    ON audit_events (task_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_action
    ON audit_events (action, occurred_at DESC, id DESC);

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS runner_id UUID REFERENCES runners(id) ON DELETE RESTRICT;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS runner_bound_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS egress_runner_id UUID REFERENCES runners(id) ON DELETE RESTRICT;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS egress_runner_bound_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS scope_revision BIGINT NOT NULL DEFAULT 0
    CHECK (scope_revision >= 0);
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS scope_frozen_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS execution_state TEXT NOT NULL DEFAULT 'unbound'
    CHECK (execution_state IN (
        'unbound','queued','assigned','dispatched','running',
        'paused_runner_offline','needs_attention','done'
    ));
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS required_capabilities TEXT[] NOT NULL DEFAULT '{}';

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_not_egress_ck;
ALTER TABLE tasks ADD CONSTRAINT tasks_runner_not_egress_ck
    CHECK (runner_id IS NULL OR egress_runner_id IS NULL OR runner_id <> egress_runner_id);

CREATE INDEX IF NOT EXISTS idx_tasks_runner
    ON tasks (runner_id) WHERE runner_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_egress_runner
    ON tasks (egress_runner_id) WHERE egress_runner_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_execution_state
    ON tasks (execution_state)
    WHERE deleted_at IS NULL
      AND execution_state IN ('queued','assigned','dispatched','running',
                              'paused_runner_offline','needs_attention');
