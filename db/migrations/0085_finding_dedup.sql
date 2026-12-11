-- Cross-job finding dedup.
--
-- The AI agent can rediscover the same vulnerability in every task that
-- touches an asset. Operators want one canonical issue with full history,
-- not one row per task. fingerprint is the normalized identity (vulnerability
-- class, title, severity, assets, and the evidence's target path). dedup_key is
-- unique only on the canonical row; duplicate rows keep their task/node
-- provenance and point at it through duplicate_of.

ALTER TABLE findings
    ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE findings
    ADD COLUMN IF NOT EXISTS dedup_key TEXT NOT NULL DEFAULT '';
ALTER TABLE findings
    ADD COLUMN IF NOT EXISTS duplicate_of BIGINT REFERENCES findings(id) ON DELETE SET NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_findings_dedup_key
    ON findings (dedup_key) WHERE dedup_key <> '';
CREATE INDEX IF NOT EXISTS idx_findings_fingerprint
    ON findings (fingerprint) WHERE fingerprint <> '';
CREATE INDEX IF NOT EXISTS idx_findings_duplicate_of
    ON findings (duplicate_of) WHERE duplicate_of IS NOT NULL;
