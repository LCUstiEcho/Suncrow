-- Approval audit on task_scope. approved_by_operator already records the
-- security decision; these columns keep who made it and when, while source
-- continues to record who proposed the row (agent/auto/manual).

ALTER TABLE task_scope ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE task_scope ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;
