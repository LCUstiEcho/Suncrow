-- A live scope revision is not effective until every execution endpoint has
-- applied it. Persisting only the desired scope let a panel crash between DB
-- commit and agent acknowledgement leave a narrowing edit marked active while
-- the tunnel still enforced the broader previous policy.
--
-- pending reservations remain visible to operators and control reconciliation
-- but are not routable. Each role records the revision it acknowledged; the
-- reservation becomes applied only when both required roles reached the
-- current scope revision. Local-worker reservations have no remote worker role.
ALTER TABLE runner_egress_reservations
    ADD COLUMN IF NOT EXISTS scope_runtime_state TEXT NOT NULL DEFAULT 'applied',
    ADD COLUMN IF NOT EXISTS scope_worker_ack_revision BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS scope_tunnel_ack_revision BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS scope_worker_request_id UUID,
    ADD COLUMN IF NOT EXISTS scope_tunnel_request_id UUID;

UPDATE runner_egress_reservations
SET scope_worker_ack_revision=scope_revision,
    scope_tunnel_ack_revision=scope_revision
WHERE scope_worker_ack_revision=0 AND scope_tunnel_ack_revision=0;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid='runner_egress_reservations'::regclass
          AND conname='ck_runner_egress_scope_runtime_state'
    ) THEN
        ALTER TABLE runner_egress_reservations
            ADD CONSTRAINT ck_runner_egress_scope_runtime_state
            CHECK (scope_runtime_state IN ('applied','pending'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_runner_egress_scope_pending
    ON runner_egress_reservations(task_id, scope_revision)
    WHERE status='active' AND scope_runtime_state='pending';
