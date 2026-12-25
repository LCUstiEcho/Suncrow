-- Passive URL observations from gau only become downstream scan targets when a
-- later stage depends on the urls step. Existing installations already seeded
-- version 1 of web-full and web-secrets, so wire those rows in place; fresh
-- databases get the same dependency graph from EnsureBuiltinProfiles.

UPDATE scan_profiles
SET definition = jsonb_set(
    jsonb_set(
        jsonb_set(
            definition,
            '{stages,4,depends_on}',
            (COALESCE(definition #> '{stages,4,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
            true
        ),
        '{stages,5,depends_on}',
        (COALESCE(definition #> '{stages,5,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
        true
    ),
    '{stages,6,depends_on}',
    (COALESCE(definition #> '{stages,6,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
    true
)
WHERE name = 'web-full'
  AND version = 1
  AND definition #>> '{stages,4,id}' = 'crawl'
  AND definition #>> '{stages,5,id}' = 'secrets'
  AND definition #>> '{stages,6,id}' = 'vulnerability';

UPDATE scan_profiles
SET definition = jsonb_set(
    jsonb_set(
        jsonb_set(
            definition,
            '{stages,3,depends_on}',
            (COALESCE(definition #> '{stages,3,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
            true
        ),
        '{stages,4,depends_on}',
        (COALESCE(definition #> '{stages,4,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
        true
    ),
    '{stages,5,depends_on}',
    (COALESCE(definition #> '{stages,5,depends_on}', '[]'::jsonb) - 'urls') || '["urls"]'::jsonb,
    true
)
WHERE name = 'web-secrets'
  AND version = 1
  AND definition #>> '{stages,3,id}' = 'crawl'
  AND definition #>> '{stages,4,id}' = 'secrets'
  AND definition #>> '{stages,5,id}' = 'secret-files';
