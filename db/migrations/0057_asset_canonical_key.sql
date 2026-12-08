-- Global asset identity and duplicate consolidation.
--
-- Before this migration a subdomain was unique by (domain, record_type), and a
-- service by its literal URL. The same host could therefore appear as
-- ("", A) and as :443 with/without the default port. canonical_key gives every
-- asset type one normalized identity and lets multi-source imports merge into
-- a single row while keeping per-source provenance.

CREATE OR REPLACE FUNCTION suncrow_canonical_url(raw TEXT) RETURNS TEXT
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN raw IS NULL THEN ''
        ELSE regexp_replace(
                 regexp_replace(
                     regexp_replace(lower(btrim(raw)), '^http://([^/]+):80(?=/|$)', 'http://\1'),
                     '^https://([^/]+):443(?=/|$)', 'https://\1'),
                 '/+$', '')
    END
$$;

CREATE OR REPLACE FUNCTION suncrow_asset_canonical_key(
    p_type TEXT, p_domain TEXT, p_ip TEXT, p_url TEXT, p_method TEXT,
    p_bundle TEXT, p_app TEXT, p_port INTEGER, p_service TEXT, p_service_type TEXT
) RETURNS TEXT
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE p_type
        WHEN 'root_domain' THEN 'root:' || lower(btrim(COALESCE(p_domain,'')))
        WHEN 'subdomain'   THEN 'sub:'  || lower(btrim(COALESCE(p_domain,'')))
        WHEN 'ip'          THEN 'ip:'   || lower(btrim(COALESCE(p_ip,'')))
        WHEN 'app' THEN 'app:' || CASE
            WHEN COALESCE(p_bundle,'') <> '' THEN 'bundle:' || btrim(p_bundle)
            ELSE 'name:' || btrim(COALESCE(p_app,''))
        END
        WHEN 'service' THEN CASE
            WHEN COALESCE(p_service_type,'') = 'http' AND COALESCE(p_url,'') <> ''
                THEN 'svc:' || suncrow_canonical_url(p_url)
            ELSE 'svc-other:' || lower(COALESCE(p_domain,'')) || '|' || COALESCE(p_ip,'') ||
                 '|' || COALESCE(p_port,0)::text || '|' || lower(COALESCE(p_service,''))
        END
        WHEN 'endpoint' THEN 'ep:' || suncrow_canonical_url(COALESCE(p_url,'')) ||
                                '|' || upper(COALESCE(p_method,''))
        ELSE COALESCE(p_type,'') || ':' || COALESCE(p_domain,p_url,p_ip,'')
    END
$$;

ALTER TABLE assets ADD COLUMN IF NOT EXISTS canonical_key TEXT;

CREATE OR REPLACE FUNCTION suncrow_assets_set_canonical_key() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.canonical_key := suncrow_asset_canonical_key(
        NEW.type, NEW.domain, NEW.ip, NEW.url, NEW.method,
        NEW.bundle_id, NEW.app_name, NEW.port, NEW.service_name, NEW.service_type);
    RETURN NEW;
END
$$;

DROP TRIGGER IF EXISTS trg_assets_canonical_key ON assets;
CREATE TRIGGER trg_assets_canonical_key
    BEFORE INSERT OR UPDATE OF type, domain, ip, url, method, bundle_id, app_name,
        port, service_name, service_type
    ON assets
    FOR EACH ROW EXECUTE FUNCTION suncrow_assets_set_canonical_key();

UPDATE assets
SET canonical_key = suncrow_asset_canonical_key(
    type, domain, ip, url, method, bundle_id, app_name, port, service_name, service_type);

-- These indexes encoded the pre-canonical identities. Drop them before the
-- merge so moving rows and folding default ports cannot hit a stale constraint;
-- the canonical indexes are recreated at the end.
DROP INDEX IF EXISTS uq_av2_subdomain;
DROP INDEX IF EXISTS uq_av2_service_http;
DROP INDEX IF EXISTS uq_av2_endpoint;

-- Merge every group that shares a canonical key. The keeper is the oldest row
-- (lowest id). Arrays are unioned, scalars keep the keeper's non-empty value,
-- provenance/task links are moved, and the duplicate is deleted.
CREATE OR REPLACE FUNCTION suncrow_merge_duplicate_assets() RETURNS INTEGER
LANGUAGE plpgsql AS $$
DECLARE
    grp RECORD;
    keeper BIGINT;
    dup BIGINT;
    i INTEGER;
    merged INTEGER := 0;
BEGIN
    FOR grp IN
        SELECT canonical_key, array_agg(id ORDER BY id) AS ids
        FROM assets
        WHERE COALESCE(canonical_key,'') <> ''
        GROUP BY canonical_key
        HAVING count(*) > 1
    LOOP
        keeper := grp.ids[1];
        FOR i IN 2..array_length(grp.ids, 1) LOOP
            dup := grp.ids[i];

            UPDATE assets a SET
                company_id = CASE
                    WHEN a.company_source = 'explicit' AND a.company_id IS NOT NULL THEN a.company_id
                    ELSE COALESCE(a.company_id, b.company_id)
                END,
                company_source = CASE
                    WHEN a.company_source = 'explicit' AND a.company_id IS NOT NULL THEN 'explicit'
                    WHEN a.company_id IS NULL AND b.company_id IS NOT NULL THEN b.company_source
                    ELSE a.company_source
                END,
                task_ids = (SELECT ARRAY(SELECT DISTINCT unnest(a.task_ids || b.task_ids))),
                domain = COALESCE(NULLIF(a.domain,''), b.domain),
                root_domain = COALESCE(NULLIF(a.root_domain,''), b.root_domain),
                ip = COALESCE(NULLIF(a.ip,''), b.ip),
                c_segment = COALESCE(a.c_segment, b.c_segment),
                port = COALESCE(a.port, b.port),
                icp = COALESCE(NULLIF(a.icp,''), b.icp),
                bound_domains = (SELECT ARRAY(SELECT DISTINCT unnest(a.bound_domains || b.bound_domains))),
                open_ports = (SELECT ARRAY(SELECT DISTINCT unnest(a.open_ports || b.open_ports))),
                record_type = COALESCE(NULLIF(a.record_type,''), b.record_type),
                record_value = (SELECT ARRAY(SELECT DISTINCT unnest(COALESCE(a.record_value,'{}') || COALESCE(b.record_value,'{}')))),
                bundle_id = COALESCE(NULLIF(a.bundle_id,''), b.bundle_id),
                app_name = COALESCE(NULLIF(a.app_name,''), b.app_name),
                category = COALESCE(NULLIF(a.category,''), b.category),
                app_description = COALESCE(NULLIF(a.app_description,''), b.app_description),
                app_icp = COALESCE(NULLIF(a.app_icp,''), b.app_icp),
                url = COALESCE(NULLIF(a.url,''), b.url),
                service_type = COALESCE(NULLIF(a.service_type,''), b.service_type),
                service_name = COALESCE(NULLIF(a.service_name,''), b.service_name),
                favicon_mmh3 = COALESCE(NULLIF(a.favicon_mmh3,''), b.favicon_mmh3),
                status_code = COALESCE(a.status_code, b.status_code),
                content_length = COALESCE(a.content_length, b.content_length),
                page_title = COALESCE(NULLIF(a.page_title,''), b.page_title),
                technologies = (SELECT ARRAY(SELECT DISTINCT unnest(a.technologies || b.technologies))),
                auth = (SELECT ARRAY(SELECT DISTINCT unnest(a.auth || b.auth))),
                method = COALESCE(NULLIF(a.method,''), b.method),
                params = (SELECT ARRAY(SELECT DISTINCT unnest(a.params || b.params))),
                extra = b.extra || a.extra,
                tls = b.tls || a.tls,
                tags = (SELECT ARRAY(SELECT DISTINCT unnest(a.tags || b.tags))),
                web_server = COALESCE(NULLIF(a.web_server,''), b.web_server),
                cdn_name = COALESCE(NULLIF(a.cdn_name,''), b.cdn_name),
                jarm = COALESCE(NULLIF(a.jarm,''), b.jarm),
                response_body_hash = COALESCE(NULLIF(a.response_body_hash,''), b.response_body_hash),
                country_code = COALESCE(NULLIF(a.country_code,''), b.country_code),
                screenshot_artifact_id = COALESCE(a.screenshot_artifact_id, b.screenshot_artifact_id),
                primary_source_kind = COALESCE(NULLIF(a.primary_source_kind,''), b.primary_source_kind),
                primary_source_ref = COALESCE(NULLIF(a.primary_source_ref,''), b.primary_source_ref),
                source_count = GREATEST(a.source_count, b.source_count),
                quality = CASE WHEN a.quality = 'ok' THEN 'ok' ELSE b.quality END,
                quality_reason = COALESCE(NULLIF(a.quality_reason,''), b.quality_reason),
                first_seen = LEAST(a.first_seen, b.first_seen),
                last_seen = GREATEST(a.last_seen, b.last_seen)
            FROM assets b
            WHERE a.id = keeper AND b.id = dup;

            INSERT INTO asset_provenance(
                asset_id, source_kind, source_ref, engine, external_id,
                source_observed_at, retrieved_at, confidence, metadata)
            SELECT keeper, source_kind, source_ref, engine, external_id,
                   source_observed_at, retrieved_at, confidence, metadata
            FROM asset_provenance WHERE asset_id = dup
            ON CONFLICT (asset_id, source_kind, source_ref, engine, external_id) DO NOTHING;
            DELETE FROM asset_provenance WHERE asset_id = dup;

            INSERT INTO task_asset_links(task_id, asset_id, source, source_summary)
            SELECT task_id, keeper, source, source_summary
            FROM task_asset_links WHERE asset_id = dup
            ON CONFLICT (task_id, asset_id) DO NOTHING;
            DELETE FROM task_asset_links WHERE asset_id = dup;

            INSERT INTO exploration_anchors(node_id, asset_id)
            SELECT node_id, keeper FROM exploration_anchors WHERE asset_id = dup
            ON CONFLICT (node_id, asset_id) DO NOTHING;
            DELETE FROM exploration_anchors WHERE asset_id = dup;

            UPDATE scan_import_items SET asset_id = keeper WHERE asset_id = dup;
            UPDATE asset_source_run_items SET asset_id = keeper WHERE asset_id = dup;

            UPDATE findings f SET asset_ids = (
                SELECT COALESCE(jsonb_agg(DISTINCT v), '[]'::jsonb)
                FROM (
                    SELECT CASE WHEN elem = to_jsonb(dup) THEN to_jsonb(keeper) ELSE elem END AS v
                    FROM jsonb_array_elements(f.asset_ids) elem
                ) s
            )
            WHERE f.asset_ids @> to_jsonb(dup);

            DELETE FROM assets WHERE id = dup;
            merged := merged + 1;
        END LOOP;
    END LOOP;
    RETURN merged;
END
$$;

SELECT suncrow_merge_duplicate_assets();

UPDATE assets
SET url = suncrow_canonical_url(url)
WHERE type IN ('service','endpoint')
  AND url IS NOT NULL
  AND url <> suncrow_canonical_url(url);

CREATE UNIQUE INDEX IF NOT EXISTS uq_av2_subdomain
    ON assets(domain) WHERE type = 'subdomain';
CREATE UNIQUE INDEX IF NOT EXISTS uq_av2_service_http
    ON assets(url) WHERE type = 'service' AND service_type = 'http';
CREATE UNIQUE INDEX IF NOT EXISTS uq_av2_endpoint
    ON assets(url, method) WHERE type = 'endpoint';
CREATE UNIQUE INDEX IF NOT EXISTS uq_av2_canonical_key
    ON assets(canonical_key) WHERE COALESCE(canonical_key,'') <> '';
CREATE INDEX IF NOT EXISTS idx_av2_canonical_key
    ON assets(canonical_key) WHERE COALESCE(canonical_key,'') <> '';

-- Zero-byte screenshots are unreadable. Clearing the reference makes the
-- automatic collector claim those assets again instead of showing a broken
-- image forever.
UPDATE assets
SET screenshot_artifact_id = NULL
WHERE screenshot_artifact_id IN (
    SELECT id FROM scan_artifacts WHERE size_bytes = 0
);
