-- Durable state for automatic asset completion (DNS/HTTP metadata).
--
-- The screenshot collector has used a per-asset attempt timestamp since
-- 0055. DNS/HTTP need the same protection plus a reason and retry schedule:
-- without it, a host with no A record or a page that times out would be
-- retried on every collector tick forever.

CREATE TABLE IF NOT EXISTS asset_completion (
    asset_id        BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('dns','http')),
    state           TEXT NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending','queued','running','done','skipped','failed')),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ,
    last_attempt_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, kind)
);

CREATE INDEX IF NOT EXISTS idx_asset_completion_due
    ON asset_completion (kind, state, next_attempt_at);
