-- The worker returns its per-task egress bridge URL in the egress_ack. Store
-- it on the active reservation so every later exec uses the same endpoint.

ALTER TABLE runner_egress_reservations
    ADD COLUMN IF NOT EXISTS worker_proxy_url TEXT NOT NULL DEFAULT '';
ALTER TABLE runner_egress_reservations
    ADD COLUMN IF NOT EXISTS worker_socks5_url TEXT NOT NULL DEFAULT '';
