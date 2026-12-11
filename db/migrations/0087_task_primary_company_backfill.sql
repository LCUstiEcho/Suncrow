-- Task creation writes company links to task_scope, but preflight, runner
-- selection and egress reservations anchor on tasks.company_id. Tasks created
-- through the current API could therefore carry an approved company grant and
-- still fail to bind runners. Backfill the legacy anchor for those tasks from
-- their first operator-approved company grant; the runtime resolver keeps
-- working for anything the backfill cannot decide.
WITH first_grant AS (
    SELECT DISTINCT ON (task_id) task_id, company_id
    FROM task_scope
    WHERE kind = 'company'
      AND company_id IS NOT NULL
      AND approved_by_operator = TRUE
      AND COALESCE(expanded, FALSE) = FALSE
    ORDER BY task_id, id
)
UPDATE tasks t
SET company_id = first_grant.company_id
FROM first_grant
WHERE t.id = first_grant.task_id
  AND t.company_id IS NULL;
