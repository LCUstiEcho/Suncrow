-- Runtime counters reported by authenticated agent heartbeats.

ALTER TABLE runners
    ADD COLUMN IF NOT EXISTS active_proxy_streams INT NOT NULL DEFAULT 0;
ALTER TABLE runners
    ADD COLUMN IF NOT EXISTS proxy_rejected_total BIGINT NOT NULL DEFAULT 0;
ALTER TABLE runners
    ADD COLUMN IF NOT EXISTS running_tasks INT NOT NULL DEFAULT 0;
