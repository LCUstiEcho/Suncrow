-- A tunnel-bound task may execute in the panel-local worker. In that mode
-- tasks.runner_id is NULL and the reservation has no remote worker identity;
-- the tunnel and the frozen scope are still required.

ALTER TABLE runner_egress_reservations
    ALTER COLUMN worker_runner_id DROP NOT NULL;

ALTER TABLE runner_egress_reservations
    DROP CONSTRAINT IF EXISTS runner_egress_reservations_distinct_ck;
ALTER TABLE runner_egress_reservations
    ADD CONSTRAINT runner_egress_reservations_distinct_ck
    CHECK (worker_runner_id IS NULL OR worker_runner_id <> tunnel_runner_id);
