-- Operator-managed nuclei templates and wordlists. Content is stored in the
-- panel database (bounded at upload) and downloaded by the node that claims a
-- work item, so remote nodes do not need a shared volume or image rebuild.

CREATE TABLE IF NOT EXISTS scan_content (
    id          BIGSERIAL PRIMARY KEY,
    kind        TEXT NOT NULL CHECK (kind IN ('wordlist','nuclei_template')),
    name        TEXT NOT NULL,
    filename    TEXT NOT NULL,
    sha256      TEXT NOT NULL,
    size_bytes  BIGINT NOT NULL CHECK (size_bytes > 0),
    body        BYTEA NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, name)
);

CREATE INDEX IF NOT EXISTS idx_scan_content_kind
    ON scan_content (kind, created_at DESC);
