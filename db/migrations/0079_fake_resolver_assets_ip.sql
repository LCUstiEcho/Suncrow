-- 0078 removed placeholder addresses from service rows and DNS record arrays,
-- but subdomain/root_domain assets keep their primary address in assets.ip and
-- the earlier upserts preserved it with COALESCE. Clear every remaining
-- placeholder and let the DNS lane refill a real address.

UPDATE assets
SET ip = NULL, c_segment = NULL, updated_at = now()
WHERE COALESCE(ip, '') ~ '^198\.1[89]\.';

UPDATE assets
SET record_value = ARRAY(
        SELECT value
        FROM unnest(record_value) AS value
        WHERE value !~ '^198\.1[89]\.'
    ),
    updated_at = now()
WHERE record_value IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM unnest(record_value) AS value
      WHERE value ~ '^198\.1[89]\.'
  );

UPDATE asset_completion c
SET state = 'skipped', next_attempt_at = now(), updated_at = now()
FROM assets a
WHERE c.asset_id = a.id
  AND c.kind = 'dns'
  AND a.type IN ('root_domain', 'subdomain')
  AND COALESCE(a.ip, '') = ''
  AND COALESCE(array_length(a.record_value, 1), 0) = 0;
