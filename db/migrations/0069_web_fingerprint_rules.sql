-- Operator-managed Web fingerprint rules. Matching happens when scan
-- observations are persisted, so a rule takes effect on the next scan result
-- without rebuilding the engine image.
CREATE TABLE IF NOT EXISTS web_fingerprint_rules (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT NOT NULL,
    field       TEXT NOT NULL
                CHECK (field IN ('title','webserver','technology','url','favicon')),
    match_type  TEXT NOT NULL DEFAULT 'contains'
                CHECK (match_type IN ('contains','equals','prefix','regex')),
    pattern     TEXT NOT NULL,
    technology  TEXT NOT NULL,
    enabled     BOOLEAN NOT NULL DEFAULT true,
    priority    INT NOT NULL DEFAULT 100,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_web_fingerprint_rules_enabled
    ON web_fingerprint_rules (enabled, priority DESC, id);
