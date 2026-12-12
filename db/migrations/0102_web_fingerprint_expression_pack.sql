-- Bundled fingerprint packs can express nested AND/OR conditions over title,
-- response headers and a bounded body preview. Operator-authored flat rules
-- stay in web_fingerprint_rules; keeping the expression pack separate means the
-- admin editor never has to render a rule tree it cannot edit safely.
CREATE TABLE IF NOT EXISTS web_fingerprint_expression_rules (
    id              BIGSERIAL PRIMARY KEY,
    fingerprint_id  TEXT NOT NULL,
    name            TEXT NOT NULL,
    technology      TEXT NOT NULL,
    category        TEXT NOT NULL DEFAULT '',
    parent_category TEXT NOT NULL DEFAULT '',
    company         TEXT NOT NULL DEFAULT '',
    expression      JSONB NOT NULL,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    priority        INT NOT NULL DEFAULT 100,
    source          TEXT NOT NULL,
    source_url      TEXT NOT NULL DEFAULT '',
    license         TEXT NOT NULL DEFAULT '',
    package         TEXT NOT NULL DEFAULT '',
    package_version TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_web_fingerprint_expression_source_id
    ON web_fingerprint_expression_rules (source, fingerprint_id);

CREATE INDEX IF NOT EXISTS idx_web_fingerprint_expression_enabled
    ON web_fingerprint_expression_rules (enabled, priority DESC, id);
