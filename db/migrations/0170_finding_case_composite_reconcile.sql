-- Composite escalation proposals and periodic issue reconciliation.
ALTER TABLE finding_case_suggestions
    ADD COLUMN IF NOT EXISTS proposed_severity TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS finding_case_reconcile_repairs (
    id         BIGSERIAL PRIMARY KEY,
    case_id    BIGINT NOT NULL,
    kind       TEXT NOT NULL,
    detail     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_finding_case_reconcile_repairs_created
    ON finding_case_reconcile_repairs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_finding_case_reconcile_repairs_case
    ON finding_case_reconcile_repairs(case_id, created_at DESC);

DROP TRIGGER IF EXISTS trg_suncrow_data_version ON finding_case_reconcile_repairs;
CREATE TRIGGER trg_suncrow_data_version AFTER INSERT OR UPDATE OR DELETE ON finding_case_reconcile_repairs
    FOR EACH STATEMENT EXECUTE FUNCTION bump_data_version();
