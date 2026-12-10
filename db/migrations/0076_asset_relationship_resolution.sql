-- Relationship targets are observed before the target asset may exist (a CNAME
-- to a subdomain that a later scan discovers, a redirect to a URL that a later
-- probe creates). The resolver scans unresolved keys frequently; a partial
-- index keeps that scan proportional to pending edges rather than the whole
-- relationship table.

CREATE INDEX IF NOT EXISTS idx_asset_relationships_unresolved
    ON asset_relationships (to_key)
    WHERE to_asset_id IS NULL AND to_key <> '';
