-- Asset quality gate for agent/scanner output.
--
-- New writes are validated in Go. This migration adds the storage used by the
-- assets review drawer and marks already-present high-confidence junk so the
-- normal asset lists can hide it without deleting evidence.

ALTER TABLE assets ADD COLUMN IF NOT EXISTS quality TEXT;
UPDATE assets SET quality = 'ok' WHERE quality IS NULL;
ALTER TABLE assets ALTER COLUMN quality SET DEFAULT 'ok';
ALTER TABLE assets ALTER COLUMN quality SET NOT NULL;
ALTER TABLE assets ADD COLUMN IF NOT EXISTS quality_reason TEXT;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'assets_quality_check'
    ) THEN
        ALTER TABLE assets ADD CONSTRAINT assets_quality_check
            CHECK (quality IN ('ok','suspicious'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_av2_quality_type
    ON assets(quality, type, last_seen DESC);

WITH candidates AS (
    SELECT id,
           CASE
               WHEN type IN ('root_domain','subdomain') AND (
                   COALESCE(btrim(domain),'') = ''
                   OR lower(btrim(domain)) IN (
                       '-','—','n/a','na','none','null','nil','undefined','unknown',
                       'not available','placeholder','tbd','待定','暂无','无','未知'
                   )
                   OR domain ~ '[[:space:]]'
                   OR length(domain) > 253
                   OR domain LIKE '%://%'
                   OR domain LIKE '.%'
                   OR domain LIKE '%..%'
                   OR domain LIKE '%.'
                   OR domain ~ '[/:@?#\[\]{}()<>"]'
                   OR position(chr(92) in domain) > 0
               ) THEN 'invalid_hostname'
               WHEN type = 'ip' AND (
                   COALESCE(ip,'') = '' OR try_inet(ip) IS NULL
               ) THEN 'invalid_ip'
               WHEN type IN ('service','endpoint')
                    AND COALESCE(ip,'') <> ''
                    AND try_inet(ip) IS NULL THEN 'invalid_ip'
               WHEN (
                   (type = 'service' AND service_type = 'http')
                   OR type = 'endpoint'
               ) AND (
                   COALESCE(btrim(url),'') = ''
                   OR length(url) > 4096
                   OR url ~ '[[:space:]]'
                   OR url !~* '^https?://'
                   OR url ~* '^https?://(unknown|n/a|na|none|null|nil|undefined|placeholder|not available)([/:?#]|$)'
               ) THEN 'invalid_url'
               WHEN type = 'endpoint' AND (
                   COALESCE(method,'') = ''
                   OR method !~ '^[A-Za-z][A-Za-z0-9-]{1,15}$'
               ) THEN 'invalid_method'
               WHEN type = 'service' AND service_type = 'other' AND (
                   (COALESCE(domain,'') = '' AND COALESCE(ip,'') = '')
                   OR COALESCE(port,0) NOT BETWEEN 1 AND 65535
                   OR COALESCE(btrim(service_name),'') = ''
                   OR lower(btrim(service_name)) IN (
                       '-','—','n/a','na','none','null','nil','undefined','unknown',
                       'not available','placeholder','tbd','待定','暂无','无','未知'
                   )
               ) THEN 'invalid_service'
               WHEN type = 'app' AND (
                   COALESCE(btrim(app_name),'') = ''
                   OR lower(btrim(app_name)) IN (
                       '-','—','n/a','na','none','null','nil','undefined','unknown',
                       'not available','placeholder','tbd','待定','暂无','无','未知'
                   )
                   OR length(app_name) > 200
                   OR app_name ~ '[[:cntrl:]]'
               ) THEN 'invalid_app'
               WHEN COALESCE(array_length(technologies,1),0) > 64
                    OR COALESCE(array_length(auth,1),0) > 32
                    OR COALESCE(array_length(params,1),0) > 200
                    OR COALESCE(array_length(record_value,1),0) > 100
                    OR COALESCE(array_length(bound_domains,1),0) > 100
                    OR COALESCE(array_length(open_ports,1),0) > 256
                    OR length(COALESCE(page_title,'')) > 512
                    OR length(COALESCE(app_description,'')) > 4000 THEN 'oversized_metadata'
           END AS reason
      FROM assets
     WHERE COALESCE(quality,'ok') = 'ok'
)
UPDATE assets a
   SET quality = 'suspicious',
       quality_reason = c.reason
  FROM candidates c
 WHERE a.id = c.id
   AND c.reason IS NOT NULL;
