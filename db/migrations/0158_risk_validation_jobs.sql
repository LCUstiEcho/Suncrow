-- Controlled POC validation runs through the scan plane. A validation job is
-- the durable link between one risk match and one scan job; the scan job keeps
-- its own lifecycle while this table owns the risk-specific conclusion.
CREATE TABLE IF NOT EXISTS risk_validation_jobs (
    id                  BIGSERIAL PRIMARY KEY,
    match_id            BIGINT NOT NULL REFERENCES risk_intel_matches(id) ON DELETE CASCADE,
    cve_id              TEXT NOT NULL,
    asset_ref_id        BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    company_id          BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    suggestion_id       BIGINT REFERENCES risk_review_suggestions(id) ON DELETE SET NULL,
    scan_job_id         BIGINT REFERENCES scan_jobs(id) ON DELETE SET NULL,
    scan_profile_id     BIGINT REFERENCES scan_profiles(id) ON DELETE SET NULL,
    template_id         TEXT NOT NULL,
    requested_by        BIGINT REFERENCES users(id) ON DELETE SET NULL,
    idempotency_key     TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'queued'
                        CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled')),
    result              TEXT NOT NULL DEFAULT ''
                        CHECK (result IN ('', 'confirmed', 'not_reproduced', 'inconclusive')),
    confirmation_level  TEXT NOT NULL DEFAULT ''
                        CHECK (confirmation_level IN ('', 'exploited')),
    conclusion_note     TEXT NOT NULL DEFAULT '',
    error_code          TEXT NOT NULL DEFAULT '',
    error               TEXT NOT NULL DEFAULT '',
    deadline_at         TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at          TIMESTAMPTZ,
    finished_at         TIMESTAMPTZ,
    CHECK ((result = 'confirmed') = (confirmation_level <> '')),
    CHECK (status <> 'completed' OR result <> '')
);

CREATE INDEX IF NOT EXISTS idx_risk_validation_match
    ON risk_validation_jobs(match_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_risk_validation_status
    ON risk_validation_jobs(status, created_at, id);
CREATE INDEX IF NOT EXISTS idx_risk_validation_scan_job
    ON risk_validation_jobs(scan_job_id) WHERE scan_job_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_validation_active
    ON risk_validation_jobs(match_id) WHERE status IN ('queued', 'running');
CREATE UNIQUE INDEX IF NOT EXISTS uq_risk_validation_idempotency
    ON risk_validation_jobs((COALESCE(requested_by, 0)), idempotency_key)
    WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_risk_validation_deadline
    ON risk_validation_jobs(deadline_at) WHERE status IN ('queued', 'running');

ALTER TABLE scan_jobs DROP CONSTRAINT IF EXISTS scan_jobs_target_source_check;
ALTER TABLE scan_jobs ADD CONSTRAINT scan_jobs_target_source_check
    CHECK (target_source IN ('manual', 'asset_library', 'fofa', 'scopesentry', 'ai', 'risk_match'));

ALTER TABLE scan_candidates
    ADD COLUMN IF NOT EXISTS template_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_scan_candidates_job_template
    ON scan_candidates(job_id, template_id);
