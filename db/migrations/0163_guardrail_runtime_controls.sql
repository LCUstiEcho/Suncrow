-- Guardrail configuration audit and runtime safety controls.
--
-- Rule changes already advance intercept_policy_state and append snapshots.
-- Non-rule configuration uses the same revision so every rule cache can tell
-- whether it still matches the current guardrail policy.

CREATE TABLE IF NOT EXISTS guardrail_change_log (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    category    TEXT NOT NULL,
    object_key  TEXT NOT NULL,
    action      TEXT NOT NULL,
    actor       TEXT NOT NULL DEFAULT '',
    source      TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    before      JSONB,
    after       JSONB
);
CREATE INDEX IF NOT EXISTS idx_guardrail_change_log_created
    ON guardrail_change_log(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_guardrail_change_log_object
    ON guardrail_change_log(category, object_key, id DESC);

-- Rate/queue rejections are recorded separately with no tool input or other
-- sensitive request data, so operators can see sustained pressure without
-- duplicating command text into another table.
CREATE TABLE IF NOT EXISTS guardrail_limit_events (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    limit_kind  TEXT NOT NULL,
    scope       TEXT NOT NULL,
    current     INTEGER NOT NULL,
    maximum     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_guardrail_limit_events_created
    ON guardrail_limit_events(created_at DESC, id DESC);

-- Defaults protect the approval queue without blocking normal work. Operators
-- can raise a value or set it to 0 (disabled) from runtime controls.
INSERT INTO settings(key, value) VALUES
    ('intercept_runtime_pause_auto_approval', 'false'),
    ('intercept_runtime_pause_llm_auto_allow', 'false'),
    ('intercept_runtime_pause_started_at', ''),
    ('intercept_pending_max_per_scope', '100'),
    ('intercept_pending_max_global', '1000'),
    ('intercept_pending_rate_per_minute', '120')
ON CONFLICT (key) DO NOTHING;
