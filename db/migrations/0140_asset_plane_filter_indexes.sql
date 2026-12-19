-- EXPLAIN (ANALYZE, BUFFERS) on a 1,000-host test scope showed the operating
-- system filter replacing a 1,000-row sequential scan with a bitmap index
-- scan. The missing_fields GIN candidate was not selected by the planner, and
-- single-column cloud tenant indexes gave only marginal benefit at 500 rows,
-- so those candidates are intentionally not installed.

CREATE INDEX IF NOT EXISTS idx_intranet_hosts_scope_os
    ON intranet_hosts(owner_scope_id, operating_system);
