-- Content-level page monitoring. Each row keeps the current normalized text
-- snapshot and the previous one, so a change can be reviewed without storing
-- unbounded history. Reads are gated by the owning company's scope rules in the
-- server layer before any outbound request is made.
CREATE TABLE IF NOT EXISTS page_monitors (
    id               BIGSERIAL PRIMARY KEY,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    asset_id         BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    url              TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT true,
    interval_minutes INT NOT NULL DEFAULT 60
                     CHECK (interval_minutes BETWEEN 5 AND 10080),
    last_hash        TEXT NOT NULL DEFAULT '',
    last_content     TEXT NOT NULL DEFAULT '',
    previous_hash    TEXT NOT NULL DEFAULT '',
    previous_content TEXT NOT NULL DEFAULT '',
    last_checked_at  TIMESTAMPTZ,
    last_changed_at  TIMESTAMPTZ,
    last_error       TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, url)
);

CREATE INDEX IF NOT EXISTS idx_page_monitors_due
    ON page_monitors (enabled, last_checked_at)
    WHERE enabled;
CREATE INDEX IF NOT EXISTS idx_page_monitors_company
    ON page_monitors (company_id, created_at DESC);
