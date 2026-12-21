-- Explicit repeat-approval eligibility. Repeat approvals remain disabled by
-- default; operators must opt a rule in.
ALTER TABLE intercept_rules
    ADD COLUMN IF NOT EXISTS repeatable BOOLEAN NOT NULL DEFAULT false;
