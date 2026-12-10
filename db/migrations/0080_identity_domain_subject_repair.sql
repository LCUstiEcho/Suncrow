-- The identity collector used to prefer assets.ip over the domain, so every
-- root_domain/subdomain with a resolved address performed an ASN lookup and
-- cached "no_records" for a week without ever asking RDAP for registration
-- facts. Let the affected domain rows run again now.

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
