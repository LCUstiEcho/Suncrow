-- A screenshot batch launches one Chromium instance per concurrent target.
-- The generic httpx default of 50 can exhaust the 2 GiB engine container and
-- leave the work item wedged. Existing installations already seeded version 1
-- of the profile, so update it in place instead of relying on the seed insert.

UPDATE scan_profiles
SET definition = jsonb_set(
    definition,
    '{stages,0,params}',
    COALESCE(definition #> '{stages,0,params}', '{}'::jsonb) ||
    '{"threads":4,"timeout":10,"retries":0,"screenshot_timeout":10,"screenshot_idle":1}'::jsonb,
    true
)
WHERE name = 'http-screenshot';
