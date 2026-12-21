-- How damaging the matched operation would be if the agent ran it, shown on
-- the interception-rules page. The label is independent of the rule action
-- (allow / ask / deny) and of the rule source. '' means "not assigned yet":
-- the startup backfill maps seeded rules by name and defaults the rest to
-- medium, without overwriting a level the operator has set.
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS risk_level TEXT NOT NULL DEFAULT '';

ALTER TABLE intercept_rules DROP CONSTRAINT IF EXISTS intercept_rules_risk_level_check;
ALTER TABLE intercept_rules ADD CONSTRAINT intercept_rules_risk_level_check
    CHECK (risk_level IN ('', 'low', 'medium', 'high', 'critical'));
