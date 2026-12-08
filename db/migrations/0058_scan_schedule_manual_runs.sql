-- Manual "run now" triggers are audited alongside scheduled slots so the
-- schedule history can point operators at the job it created.
ALTER TABLE scan_schedule_runs DROP CONSTRAINT IF EXISTS scan_schedule_runs_state_check;
ALTER TABLE scan_schedule_runs ADD CONSTRAINT scan_schedule_runs_state_check
    CHECK (state IN ('fired','skipped_overlap','skipped_missed','blocked_scope','failed','manual'));
