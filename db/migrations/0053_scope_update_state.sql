-- A scope edit that cannot be acknowledged by both bound agents must pause the
-- task while keeping runner_id/egress_runner_id. Clearing the binding would
-- make the router treat it as "unbound" and fall back to the panel's legacy
-- local network path, bypassing the tunnel.

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_execution_state_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_execution_state_check
    CHECK (execution_state IN (
        'unbound','queued','assigned','dispatched','running',
        'paused_runner_offline','paused_scope_update','needs_attention','done'
    ));

DROP INDEX IF EXISTS idx_tasks_execution_state;
CREATE INDEX IF NOT EXISTS idx_tasks_execution_state
    ON tasks (execution_state)
    WHERE deleted_at IS NULL
      AND execution_state IN ('queued','assigned','dispatched','running',
                              'paused_runner_offline','paused_scope_update',
                              'needs_attention');
