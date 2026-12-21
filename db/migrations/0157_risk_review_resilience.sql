-- Track review worker attempts so an expired lease can be resumed a bounded
-- number of times without turning a transient restart into a terminal run.
ALTER TABLE risk_review_runs
    ADD COLUMN IF NOT EXISTS attempt_count INT NOT NULL DEFAULT 0;

ALTER TABLE risk_review_runs
    DROP CONSTRAINT IF EXISTS ck_risk_review_runs_attempt_count;
ALTER TABLE risk_review_runs
    ADD CONSTRAINT ck_risk_review_runs_attempt_count
    CHECK (attempt_count >= 0);
