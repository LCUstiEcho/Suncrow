-- Read-only Sliver listener/job mirror.
--
-- Sliver remains the source of truth. The panel never starts, stops or edits a
-- listener; it only mirrors GetJobs so an operator can see which listener a
-- session belongs to without opening a second Sliver client. Payload
-- generation and distribution stay outside the Access Plane.

CREATE TABLE IF NOT EXISTS c2_listeners (
    id              BIGSERIAL PRIMARY KEY,
    provider_id     BIGINT NOT NULL REFERENCES c2_providers(id) ON DELETE CASCADE,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    external_job_id TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    protocol        TEXT NOT NULL DEFAULT '',
    port            INT CHECK (port IS NULL OR port BETWEEN 1 AND 65535),
    domains         TEXT[] NOT NULL DEFAULT '{}',
    profile_name    TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'online'
                      CHECK (status IN ('online','stale')),
    first_seen_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_synced_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (external_job_id <> '')
);

CREATE UNIQUE INDEX IF NOT EXISTS c2_listeners_provider_job_uq
    ON c2_listeners (provider_id, external_job_id);
CREATE INDEX IF NOT EXISTS c2_listeners_company_status
    ON c2_listeners (company_id, status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS c2_listeners_provider
    ON c2_listeners (provider_id, last_seen_at DESC);

DROP TRIGGER IF EXISTS trg_c2_listeners_upd ON c2_listeners;
CREATE TRIGGER trg_c2_listeners_upd BEFORE UPDATE ON c2_listeners
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
