-- Durable API-documentation write-gate arming state. Previously this lived
-- only in process memory, so a restart or another instance could interpret a
-- missing map entry as "never triggered". TTL cleanup happens on writes.
CREATE TABLE IF NOT EXISTS intercept_api_docs_state (
    actor_key  TEXT NOT NULL,
    host       TEXT NOT NULL,
    armed_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (actor_key, host)
);
CREATE INDEX IF NOT EXISTS idx_intercept_api_docs_state_expires
    ON intercept_api_docs_state(expires_at);
