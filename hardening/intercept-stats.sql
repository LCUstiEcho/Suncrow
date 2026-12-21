\if :{?days}
\else
\set days 7
\endif

\echo 'Intercept rule activity, last' :days 'days'

WITH period AS (
    SELECT now() - make_interval(days => :'days'::int) AS since
),
per_rule AS (
    SELECT r.id,
           r.name,
           r.action,
           r.enabled,
           r.priority,
           count(p.id) AS hits,
           count(p.id) FILTER (WHERE p.status = 'allowed') AS allowed,
           count(p.id) FILTER (WHERE p.status = 'denied') AS denied,
           count(p.id) FILTER (WHERE p.status = 'timeout') AS timeout,
           count(p.id) FILTER (WHERE p.status = 'pending') AS pending,
           max(p.created_at) AS last_hit
    FROM intercept_rules r
    LEFT JOIN intercept_pending p
      ON p.rule_id = r.id
     AND p.created_at >= (SELECT since FROM period)
     AND COALESCE(p.decision_source, '') <> 'repeat'
    GROUP BY r.id, r.name, r.action, r.enabled, r.priority
)
SELECT name,
       action,
       enabled,
       priority,
       hits,
       allowed,
       denied,
       timeout,
       pending,
       CASE WHEN allowed + denied + timeout > 0
            THEN round(100.0 * allowed / (allowed + denied + timeout), 1)
            ELSE NULL
       END AS approved_pct,
       last_hit
FROM per_rule
WHERE hits > 0
   OR (action = 'ask' AND (name LIKE '[built-in] %' OR name LIKE '[guardrail] %'))
ORDER BY hits DESC, priority DESC, id;

\echo 'Summary, all rules'

WITH period AS (
    SELECT now() - make_interval(days => :'days'::int) AS since
),
hits AS (
    SELECT p.*
    FROM intercept_pending p, period w
    WHERE p.created_at >= w.since
      AND COALESCE(p.decision_source, '') <> 'repeat'
)
SELECT count(*) AS hits,
       count(*) FILTER (WHERE status = 'allowed') AS allowed,
       count(*) FILTER (WHERE status = 'denied') AS denied,
       count(*) FILTER (WHERE status = 'timeout') AS timeout,
       count(*) FILTER (WHERE status = 'pending') AS pending,
       count(DISTINCT rule_id) FILTER (WHERE rule_id IS NOT NULL) AS rules_hit,
       round(100.0 * count(*) FILTER (WHERE status = 'allowed')
             / NULLIF(count(*) FILTER (WHERE status IN ('allowed', 'denied', 'timeout')), 0), 1) AS approved_pct
FROM hits;

\echo 'Summary, V7 rules'

WITH period AS (
    SELECT now() - make_interval(days => :'days'::int) AS since
),
v7 AS (
    SELECT id
    FROM intercept_rules
    WHERE name IN (
        '[guardrail] Interpreter recursive delete',
        '[guardrail] Interpreter system-path delete',
        '[guardrail] Encoded inline code execution',
        '[guardrail] Cloud SDK destructive call',
        '[guardrail] Destructive MCP tool'
    )
),
hits AS (
    SELECT p.*
    FROM intercept_pending p, period w
    WHERE p.created_at >= w.since
      AND p.rule_id IN (SELECT id FROM v7)
      AND COALESCE(p.decision_source, '') <> 'repeat'
)
SELECT count(*) AS hits,
       count(*) FILTER (WHERE status = 'allowed') AS allowed,
       count(*) FILTER (WHERE status = 'denied') AS denied,
       count(*) FILTER (WHERE status = 'timeout') AS timeout,
       count(*) FILTER (WHERE status = 'pending') AS pending,
       round(100.0 * count(*) FILTER (WHERE status = 'allowed')
             / NULLIF(count(*) FILTER (WHERE status IN ('allowed', 'denied', 'timeout')), 0), 1) AS approved_pct
FROM hits;

\echo 'Prompt sources (rule vs target)'

WITH period AS (
    SELECT now() - make_interval(days => :'days'::int) AS since
),
prompts AS (
    SELECT p.*
    FROM intercept_pending p, period w
    WHERE p.created_at >= w.since
      AND COALESCE(p.decision_source, '') <> 'repeat'
      AND (p.target_key IS NOT NULL
           OR (p.rule_id IS NOT NULL AND p.decided_by <> 'rule'))
)
SELECT count(*) AS prompts,
       count(*) FILTER (WHERE rule_id IS NOT NULL AND target_key IS NULL) AS rule_only,
       count(*) FILTER (WHERE rule_id IS NOT NULL AND target_key IS NOT NULL) AS merged_rule_target,
       count(*) FILTER (WHERE rule_id IS NULL AND target_key IS NOT NULL) AS target_only,
       count(*) FILTER (WHERE status = 'pending') AS still_pending,
       count(*) FILTER (WHERE status = 'timeout') AS timed_out
FROM prompts;

\echo 'Target gate outcomes'

WITH period AS (
    SELECT now() - make_interval(days => :'days'::int) AS since
)
SELECT CASE
           WHEN target_key IS NOT NULL AND reason = 'new_ip' THEN 'approval: new_ip'
           WHEN target_key IS NOT NULL THEN 'approval: no_pin'
           WHEN reason LIKE 'TARGET_%' THEN split_part(reason, ':', 1)
           ELSE left(reason, 40)
       END AS outcome,
       status,
       count(*) AS rows
FROM intercept_pending p, period w
WHERE p.created_at >= w.since
  AND p.decision_source = 'target'
GROUP BY 1, 2
ORDER BY 3 DESC;
