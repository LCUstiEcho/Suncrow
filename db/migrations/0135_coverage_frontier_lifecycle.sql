-- Separate current frontier membership from historical evidence state.
--
-- Cells used to be append-only: removing a mode, scope entry or goal risk class
-- left its old cells counted forever, occupying the 2000-cell quota and keeping
-- the coverage gate closed. Deleting cells is not an option because history
-- cascades from the cell. active=false retires a cell from the current frontier
-- while preserving it and its audit trail; reconcile reactivates it at untested
-- if the same surface/risk pair later re-enters scope.
ALTER TABLE coverage_frontier
    ADD COLUMN IF NOT EXISTS active BOOLEAN NOT NULL DEFAULT TRUE;

CREATE INDEX IF NOT EXISTS idx_coverage_frontier_current
    ON coverage_frontier(task_id, state, risk_area, surface)
    WHERE active;
