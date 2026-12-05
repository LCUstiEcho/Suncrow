-- Last observed connection and quota state for each LLM profile.
--
-- The result is one JSON document owned by the server's LLM check layer so
-- adding a provider-specific quota field never requires a schema migration.
-- Deleting a profile removes its observation through the foreign key.
CREATE TABLE IF NOT EXISTS llm_provider_checks (
    profile_id BIGINT PRIMARY KEY REFERENCES llm_profiles(id) ON DELETE CASCADE,
    result     JSONB NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_llm_provider_checks_checked
    ON llm_provider_checks (checked_at DESC);
