-- Stable advisory matches for external vulnerability intelligence. The
-- legacy matched_assets/matched_companies arrays remain as a compatibility
-- cache until every reader has moved to these rows.

CREATE TABLE IF NOT EXISTS risk_intel_matches (
    id                BIGSERIAL PRIMARY KEY,
    cve_id            TEXT NOT NULL REFERENCES risk_intel_cves(cve_id) ON DELETE CASCADE,
    asset_ref_id      BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    active            BOOLEAN NOT NULL DEFAULT TRUE,
    match_reasons     TEXT[] NOT NULL DEFAULT '{}',
    matcher_version   TEXT NOT NULL DEFAULT '',
    evidence_level    TEXT NOT NULL DEFAULT 'fingerprint_matched'
                      CHECK (evidence_level IN (
                          'fingerprint_matched', 'confirmed_present', 'confirmed_exploited'
                      )),
    triage_state      TEXT NOT NULL DEFAULT 'pending_review'
                      CHECK (triage_state IN ('pending_review', 'in_review', 'ignored', 'closed')),
    revision          BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    first_matched_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_matched_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    cleared_at        TIMESTAMPTZ,
    triage_updated_at TIMESTAMPTZ,
    triage_updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    triage_reason     TEXT NOT NULL DEFAULT '',
    UNIQUE (cve_id, asset_ref_id),
    CHECK (NOT active OR (cardinality(match_reasons) > 0 AND matcher_version <> '')),
    CHECK (active OR cleared_at IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS idx_risk_intel_matches_cve_active
    ON risk_intel_matches(cve_id) WHERE active;
CREATE INDEX IF NOT EXISTS idx_risk_intel_matches_ref_active
    ON risk_intel_matches(asset_ref_id) WHERE active;
CREATE INDEX IF NOT EXISTS idx_risk_intel_matches_triage
    ON risk_intel_matches(triage_state, evidence_level) WHERE active;

-- epss_checked_at records an attempt; this flag records whether the feed
-- actually returned a score, so a true 0.0 remains distinct from "not scored".
ALTER TABLE risk_intel_cves
    ADD COLUMN IF NOT EXISTS epss_scored BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE risk_intel_cves
SET epss_scored = TRUE
WHERE epss_checked_at IS NOT NULL;

-- Existing arrays were produced by the legacy matcher. Import their external
-- mappings without inventing evidence; the first complete rematch replaces
-- this provenance with matcher-versioned reason codes.
INSERT INTO risk_intel_matches
    (cve_id, asset_ref_id, active, match_reasons, matcher_version,
     first_matched_at, last_matched_at)
SELECT DISTINCT
    c.cve_id,
    r.id,
    TRUE,
    ARRAY['legacy_array_import'],
    'legacy-0081',
    COALESCE(c.updated_at, now()),
    COALESCE(c.updated_at, now())
FROM risk_intel_cves c
CROSS JOIN LATERAL unnest(c.matched_assets) AS legacy_asset_id
JOIN asset_refs r
  ON r.plane = 'external'
 AND r.local_id = legacy_asset_id
WHERE legacy_asset_id > 0
ON CONFLICT (cve_id, asset_ref_id) DO NOTHING;
