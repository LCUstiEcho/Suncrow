-- Legal authorization to test a company. This is deliberately separate from
-- company_scope: scope records asset ownership, authorization records the
-- operator's permission window and can be revoked independently.

CREATE TABLE IF NOT EXISTS company_authorizations (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    authorized_by     TEXT NOT NULL,
    authorization_ref TEXT NOT NULL,
    starts_at         TIMESTAMPTZ NOT NULL,
    ends_at           TIMESTAMPTZ NOT NULL,
    status            TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active','expired','revoked')),
    document_url      TEXT NOT NULL DEFAULT '',
    scope_snapshot    JSONB NOT NULL DEFAULT '{}'::jsonb,
    revoked_by        TEXT NOT NULL DEFAULT '',
    revoked_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT company_authorizations_window_ck CHECK (ends_at > starts_at),
    UNIQUE (company_id, authorization_ref)
);

CREATE INDEX IF NOT EXISTS idx_company_authorizations_company
    ON company_authorizations (company_id, ends_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_company_authorizations_active
    ON company_authorizations (company_id, ends_at DESC)
    WHERE status = 'active';
