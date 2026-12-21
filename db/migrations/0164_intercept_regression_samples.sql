-- Guardrail regression samples. Samples are stored in redacted form by the
-- API and are used to evaluate candidate rule patterns before a change.

CREATE TABLE IF NOT EXISTS intercept_regression_samples (
    id          BIGSERIAL PRIMARY KEY,
    rule_id     BIGINT REFERENCES intercept_rules(id) ON DELETE SET NULL,
    label       TEXT NOT NULL CHECK (label IN ('should_block', 'false_positive', 'legit_allow', 'danger_baseline')),
    tool_name   TEXT NOT NULL,
    input       TEXT NOT NULL,
    input_hash  TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    source      TEXT NOT NULL DEFAULT 'manual',
    created_by  TEXT NOT NULL DEFAULT '',
    redacted    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_intercept_regression_samples_dedup
    ON intercept_regression_samples (COALESCE(rule_id, 0), label, tool_name, input_hash);
CREATE INDEX IF NOT EXISTS idx_intercept_regression_samples_rule
    ON intercept_regression_samples (rule_id, label, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_intercept_regression_samples_created
    ON intercept_regression_samples (created_at DESC, id DESC);
