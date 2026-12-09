-- Candidate categories separate vulnerabilities from takeovers and secret
-- exposures. They share the same triage flow but need different UI badges and
-- filters, and today everything is implicitly a vulnerability.
ALTER TABLE scan_candidates
    ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'vulnerability';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'scan_candidates_category_check'
    ) THEN
        ALTER TABLE scan_candidates
            ADD CONSTRAINT scan_candidates_category_check
            CHECK (category IN ('vulnerability', 'takeover', 'secret', 'exposure'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_scan_candidates_job_category
    ON scan_candidates (job_id, category, id DESC);
