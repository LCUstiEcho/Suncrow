-- Bind coverage declarations to explicit task-local evidence references.
--
-- These columns are audit metadata only: the frontier transition is decided by
-- server-side verification in the caller, never by a worker-supplied outcome.
-- Nullable columns keep existing ledger history readable without a backfill.
ALTER TABLE coverage_ledger
    ADD COLUMN IF NOT EXISTS test_fact_id BIGINT,
    ADD COLUMN IF NOT EXISTS finding_id BIGINT,
    ADD COLUMN IF NOT EXISTS confirmed_state TEXT NOT NULL DEFAULT '';

ALTER TABLE coverage_ledger_history
    ADD COLUMN IF NOT EXISTS test_fact_id BIGINT,
    ADD COLUMN IF NOT EXISTS finding_id BIGINT,
    ADD COLUMN IF NOT EXISTS confirmed_state TEXT NOT NULL DEFAULT '';
