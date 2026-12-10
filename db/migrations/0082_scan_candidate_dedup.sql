-- Cross-job candidate dedup.
--
-- Scanner output is per job: the same nuclei template or directory hit is
-- re-emitted every time a job runs. Operators and the AI agent care about one
-- identity per issue, not one row per job. fingerprint is the normalized
-- identity; dedup_key scopes it to a company and is unique only on the
-- canonical row. Duplicate rows are kept (they still belong to their job and
-- carry the original observation) and point at the canonical row.

ALTER TABLE scan_candidates
    ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE scan_candidates
    ADD COLUMN IF NOT EXISTS dedup_key TEXT NOT NULL DEFAULT '';
ALTER TABLE scan_candidates
    ADD COLUMN IF NOT EXISTS duplicate_of BIGINT REFERENCES scan_candidates(id) ON DELETE SET NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_candidates_dedup_key
    ON scan_candidates (dedup_key) WHERE dedup_key <> '';
CREATE INDEX IF NOT EXISTS idx_scan_candidates_fingerprint
    ON scan_candidates (fingerprint) WHERE fingerprint <> '';
CREATE INDEX IF NOT EXISTS idx_scan_candidates_duplicate_of
    ON scan_candidates (duplicate_of) WHERE duplicate_of IS NOT NULL;
