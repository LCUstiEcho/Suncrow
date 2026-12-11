-- Fingerprint rules now carry provenance so operators can see where a rule
-- came from, which package/version installed it, and under what license it may
-- be redistributed. Built-in rules are seeded from the Suncrow starter pack.

ALTER TABLE web_fingerprint_rules
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual',
    ADD COLUMN IF NOT EXISTS source_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS license TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS package TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS package_version TEXT NOT NULL DEFAULT '';

UPDATE web_fingerprint_rules
SET source = 'manual'
WHERE source = '';

CREATE INDEX IF NOT EXISTS idx_web_fingerprint_rules_source
    ON web_fingerprint_rules (source, package, id);

CREATE INDEX IF NOT EXISTS idx_web_fingerprint_rules_package
    ON web_fingerprint_rules (package, package_version)
    WHERE package <> '';
