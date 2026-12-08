-- Attribute IP assets created by DNS completion to the company of the domains
-- that answer from them. The insert path now does this, but rows created before
-- that change stayed unassigned when the company scope contained only domains.
--
-- A shared address is left unassigned unless every matching bound domain names
-- one company: the IP may still be attributed by an IP/CIDR rule later.
WITH ip_domains AS (
    SELECT a.id AS asset_id, cs.company_id
    FROM assets a
    CROSS JOIN LATERAL unnest(COALESCE(a.bound_domains,'{}')) AS d(domain)
    JOIN company_scope cs
      ON cs.kind = 'domain'
     AND (d.domain = cs.domain OR d.domain LIKE '%.' || cs.domain)
    WHERE a.company_id IS NULL
      AND a.type = 'ip'
), unique_ip AS (
    SELECT asset_id, min(company_id) AS company_id
    FROM ip_domains
    GROUP BY asset_id
    HAVING count(DISTINCT company_id) = 1
)
UPDATE assets a
SET company_id = unique_ip.company_id, company_source = 'scope'
FROM unique_ip
WHERE a.id = unique_ip.asset_id;
