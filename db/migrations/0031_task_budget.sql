-- Per-task LLM run budgets. 0 = inherit the global default, -1 = explicitly
-- unlimited, >0 = cap in tokens or metered turns.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS budget_tokens BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS budget_turns  BIGINT NOT NULL DEFAULT 0;
