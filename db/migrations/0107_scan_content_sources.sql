-- Signed distribution for immutable scan-content packages. Operators can add
-- an HTTPS index, verify the Ed25519 envelope, and import wordlist or nuclei
-- template ZIPs while retaining source, license, version and digest metadata.

CREATE TABLE IF NOT EXISTS scan_content_sources (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    index_url      TEXT NOT NULL,
    public_key     TEXT NOT NULL,
    allow_http     BOOLEAN NOT NULL DEFAULT false,
    enabled        BOOLEAN NOT NULL DEFAULT true,
    last_synced_at TIMESTAMPTZ,
    last_error     TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (index_url)
);

CREATE TABLE IF NOT EXISTS scan_content_source_entries (
    id              BIGSERIAL PRIMARY KEY,
    source_id       BIGINT NOT NULL REFERENCES scan_content_sources(id) ON DELETE CASCADE,
    slug            TEXT NOT NULL,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('wordlist','nuclei_template')),
    version         TEXT NOT NULL,
    package_url     TEXT NOT NULL,
    package_sha256  TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    license         TEXT NOT NULL DEFAULT '',
    source_url      TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'failed'
                    CHECK (status IN ('imported','skipped','failed')),
    content_created INT NOT NULL DEFAULT 0,
    content_skipped INT NOT NULL DEFAULT 0,
    content_failed  INT NOT NULL DEFAULT 0,
    error           TEXT NOT NULL DEFAULT '',
    fetched_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    imported_at     TIMESTAMPTZ,
    UNIQUE (source_id, slug, version)
);

CREATE INDEX IF NOT EXISTS idx_scan_content_source_entries_status
    ON scan_content_source_entries (source_id, status, slug, version);
