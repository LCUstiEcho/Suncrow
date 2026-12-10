-- External vulnerability intelligence for the risk calendar. One row per CVE:
-- disclosure date, optional CISA KEV dates, EPSS score, and the assets whose
-- fingerprints match the CVE's CPEs. Matches are advisory: the calendar links
-- to verification, it does not claim exploitation.

CREATE TABLE IF NOT EXISTS risk_intel_cves (
    cve_id            TEXT PRIMARY KEY,
    title             TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    vendor            TEXT NOT NULL DEFAULT '',
    product           TEXT NOT NULL DEFAULT '',
    severity          TEXT NOT NULL DEFAULT '',
    cvss              REAL NOT NULL DEFAULT 0,
    epss              REAL NOT NULL DEFAULT 0,
    epss_percentile   REAL NOT NULL DEFAULT 0,
    epss_checked_at   TIMESTAMPTZ,
    disclosed_at      DATE,
    kev_added_at      DATE,
    kev_due_at        DATE,
    ransomware_use    TEXT NOT NULL DEFAULT '',
    cpes              TEXT[] NOT NULL DEFAULT '{}',
    matched_assets    BIGINT[] NOT NULL DEFAULT '{}',
    matched_companies BIGINT[] NOT NULL DEFAULT '{}',
    source            TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_risk_intel_disclosed
    ON risk_intel_cves (disclosed_at DESC) WHERE disclosed_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_risk_intel_kev
    ON risk_intel_cves (kev_added_at DESC) WHERE kev_added_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_risk_intel_due
    ON risk_intel_cves (kev_due_at) WHERE kev_due_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_risk_intel_assets
    ON risk_intel_cves USING GIN (matched_assets);
CREATE INDEX IF NOT EXISTS idx_risk_intel_companies
    ON risk_intel_cves USING GIN (matched_companies);

CREATE TABLE IF NOT EXISTS risk_intel_sync_state (
    source       TEXT PRIMARY KEY,
    last_sync_at TIMESTAMPTZ,
    last_error   TEXT NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
