-- Asset enrichment and scan artifacts.
--
-- Scanner observations enrich the current-state assets table without storing
-- raw bodies or screenshots there. Large output lives in scan_artifacts and is
-- addressed by a content hash.

ALTER TABLE assets ADD COLUMN IF NOT EXISTS web_server TEXT;
UPDATE assets SET web_server = '' WHERE web_server IS NULL;
ALTER TABLE assets ALTER COLUMN web_server SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN web_server SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS cdn_name TEXT;
UPDATE assets SET cdn_name = '' WHERE cdn_name IS NULL;
ALTER TABLE assets ALTER COLUMN cdn_name SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN cdn_name SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS jarm TEXT;
UPDATE assets SET jarm = '' WHERE jarm IS NULL;
ALTER TABLE assets ALTER COLUMN jarm SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN jarm SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS tags TEXT[];
UPDATE assets SET tags = '{}' WHERE tags IS NULL;
ALTER TABLE assets ALTER COLUMN tags SET DEFAULT '{}';
ALTER TABLE assets ALTER COLUMN tags SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS tls JSONB;
UPDATE assets SET tls = '{}' WHERE tls IS NULL;
ALTER TABLE assets ALTER COLUMN tls SET DEFAULT '{}';
ALTER TABLE assets ALTER COLUMN tls SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS response_body_hash TEXT;
UPDATE assets SET response_body_hash = '' WHERE response_body_hash IS NULL;
ALTER TABLE assets ALTER COLUMN response_body_hash SET DEFAULT '';
ALTER TABLE assets ALTER COLUMN response_body_hash SET NOT NULL;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS first_seen TIMESTAMPTZ;
UPDATE assets SET first_seen = created_at WHERE first_seen IS NULL;
ALTER TABLE assets ALTER COLUMN first_seen SET DEFAULT now();
ALTER TABLE assets ALTER COLUMN first_seen SET NOT NULL;

CREATE INDEX IF NOT EXISTS idx_assets_web_server
    ON assets (web_server, last_seen DESC)
    WHERE web_server <> '';
CREATE INDEX IF NOT EXISTS idx_assets_cdn_name
    ON assets (cdn_name, last_seen DESC)
    WHERE cdn_name <> '';
CREATE INDEX IF NOT EXISTS idx_assets_jarm
    ON assets (jarm)
    WHERE jarm <> '';
CREATE INDEX IF NOT EXISTS idx_assets_tags
    ON assets USING GIN (tags)
    WHERE cardinality(tags) > 0;
CREATE INDEX IF NOT EXISTS idx_assets_first_seen
    ON assets (first_seen DESC);

CREATE TABLE IF NOT EXISTS scan_artifacts (
    id            BIGSERIAL PRIMARY KEY,
    job_id        BIGINT NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    run_id        BIGINT NOT NULL REFERENCES scan_runs(id) ON DELETE CASCADE,
    work_item_id  BIGINT NOT NULL REFERENCES scan_work_items(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL,
    filename      TEXT NOT NULL,
    content_type  TEXT NOT NULL DEFAULT '',
    size_bytes    BIGINT NOT NULL DEFAULT 0
                  CHECK (size_bytes >= 0),
    sha256        TEXT NOT NULL,
    storage_path  TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (run_id, sha256)
);

CREATE INDEX IF NOT EXISTS idx_scan_artifacts_job
    ON scan_artifacts (job_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_scan_artifacts_work_item
    ON scan_artifacts (work_item_id, created_at DESC);
