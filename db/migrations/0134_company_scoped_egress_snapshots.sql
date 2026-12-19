-- Company snapshots share their primary key with the grant that produced them.
--
-- Migration 0024 used (task_id, kind, value) as the key. Two approved companies
-- covering the same domain therefore collided, and deleting either company's
-- task_scope grant deleted the other company's still-valid frozen entry.
-- company_id is part of the snapshot identity; allowlist consumers continue to
-- deduplicate values only after selecting every approved company for the task.
--
-- Rows without company_id cannot be attributed to an approved company and are
-- deliberately not carried forward: the old task-wide frontier query treated
-- them as task egress, so preserving them would preserve an orphan grant.
ALTER TABLE task_scope_egress RENAME TO task_scope_egress_legacy_0134;

CREATE TABLE task_scope_egress (
    task_id    BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('domain','cidr')),
    value      TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, company_id, kind, value)
);

INSERT INTO task_scope_egress(task_id, company_id, kind, value, created_at)
SELECT task_id, company_id, kind, value, min(created_at)
FROM task_scope_egress_legacy_0134
WHERE company_id IS NOT NULL
GROUP BY task_id, company_id, kind, value;

DROP TABLE task_scope_egress_legacy_0134;
CREATE INDEX idx_task_scope_egress_company ON task_scope_egress(company_id);
