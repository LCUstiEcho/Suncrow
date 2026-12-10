-- Repair assets polluted by a local fake-IP DNS resolver (Clash/Surge
-- "fake-IP" mode returns 198.18.0.0/15 placeholders for proxied names).
--
-- The ingestion path now rejects these addresses, and domain enrichment falls
-- back to DNS-over-HTTPS when it sees one. This migration removes the rows
-- written before that guard existed. Service and endpoint rows keep their URL
-- identity; only the placeholder address is cleared so the DNS lane can fill
-- the real address on its next pass.

DELETE FROM asset_dns_records
WHERE record_type IN ('A', 'AAAA')
  AND value ~ '^198\.1[89]\.';

UPDATE asset_services
SET ip = ''
WHERE ip ~ '^198\.1[89]\.';

UPDATE assets
SET ip = NULL, c_segment = NULL, updated_at = now()
WHERE type IN ('service', 'endpoint')
  AND COALESCE(ip, '') ~ '^198\.1[89]\.';

UPDATE assets
SET record_value = ARRAY(
        SELECT value
        FROM unnest(record_value) AS value
        WHERE value !~ '^198\.1[89]\.'
    ),
    updated_at = now()
WHERE type = 'subdomain'
  AND record_value IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM unnest(record_value) AS value
      WHERE value ~ '^198\.1[89]\.'
  );

DELETE FROM assets
WHERE type = 'ip'
  AND COALESCE(ip, '') ~ '^198\.1[89]\.';

-- Services and endpoints that lost their placeholder address can be resolved
-- again immediately; the enrich engine will use DoH if the local resolver
-- still answers with a placeholder.
UPDATE asset_completion c
SET state = 'skipped', next_attempt_at = now(), updated_at = now()
FROM assets a
WHERE c.asset_id = a.id
  AND c.kind = 'dns'
  AND a.type IN ('service', 'endpoint')
  AND COALESCE(a.ip, '') = ''
  AND COALESCE(a.url, '') <> '';

UPDATE asset_completion c
SET state = 'skipped', next_attempt_at = now(), updated_at = now()
FROM assets a
WHERE c.asset_id = a.id
  AND c.kind = 'dns'
  AND a.type = 'subdomain'
  AND COALESCE(array_length(a.record_value, 1), 0) = 0;

-- Identity rows written before the root-domain fix cached "no_records" for
-- seven days even though the registry had data. Let them run again now.
UPDATE asset_completion c
SET state = 'skipped', next_attempt_at = now(), updated_at = now()
FROM assets a
WHERE c.asset_id = a.id
  AND c.kind = 'identity'
  AND c.state IN ('skipped', 'failed')
  AND a.type IN ('root_domain', 'subdomain')
  AND NOT EXISTS (
      SELECT 1 FROM asset_identities i
      WHERE i.asset_id = a.id AND i.kind IN ('rdap', 'whois')
  );
