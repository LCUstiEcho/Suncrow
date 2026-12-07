-- Task-level egress reservations. A reservation binds one task to one worker
-- and one tunnel for one frozen scope revision. The plaintext token is shown
-- to the operator once and stored only as a SHA-256 hash.

CREATE TABLE IF NOT EXISTS runner_egress_reservations (
    id               BIGSERIAL PRIMARY KEY,
    reservation_id   UUID NOT NULL UNIQUE,
    task_id          BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    worker_runner_id UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    tunnel_runner_id UUID NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    scope_revision   BIGINT NOT NULL CHECK (scope_revision >= 0),
    scope_snapshot   JSONB NOT NULL DEFAULT '{}'::jsonb,
    token_hash       TEXT NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    status           TEXT NOT NULL DEFAULT 'active'
                       CHECK (status IN ('active','revoked','expired')),
    max_streams      INT NOT NULL DEFAULT 16 CHECK (max_streams BETWEEN 1 AND 64),
    active_streams   INT NOT NULL DEFAULT 0 CHECK (active_streams >= 0),
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL,
    last_used_at     TIMESTAMPTZ,
    revoked_at       TIMESTAMPTZ,
    CONSTRAINT runner_egress_reservations_distinct_ck
        CHECK (worker_runner_id <> tunnel_runner_id),
    CONSTRAINT runner_egress_reservations_expiry_ck
        CHECK (expires_at > created_at)
);

CREATE UNIQUE INDEX IF NOT EXISTS runner_egress_reservations_task_active_uq
    ON runner_egress_reservations (task_id)
    WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_runner_egress_reservations_tunnel
    ON runner_egress_reservations (tunnel_runner_id, status, expires_at DESC);
CREATE INDEX IF NOT EXISTS idx_runner_egress_reservations_worker
    ON runner_egress_reservations (worker_runner_id, status, expires_at DESC);

-- Request-id replay protection belongs to the tunnel process because a stream
-- is only opened once per request and the cache can expire with the session.
-- No request history is persisted here.
