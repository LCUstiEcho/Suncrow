-- Refine canonical duplicate consolidation.
--
-- 0057 merges provenance and task links but left a few per-asset fields behind
-- on the removed row: favicon URL, screenshot attempt state, an explicit
-- company attribution, and the denormalised source count when both rows carried
-- the same source kind. Recompute those from the moved provenance so a manual
-- merge behaves the same as the automatic upserts.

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
                    WHEN b.company_source = 'explicit' AND b.company_id IS NOT NULL THEN b.company_id
                    ELSE COALESCE(a.company_id, b.company_id)
                END,
                company_source = CASE
                    WHEN a.company_source = 'explicit' AND a.company_id IS NOT NULL THEN 'explicit'
                    WHEN b.company_source = 'explicit' AND b.company_id IS NOT NULL THEN 'explicit'
                    WHEN a.company_id IS NULL THEN b.company_source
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
                favicon_url = COALESCE(NULLIF(a.favicon_url,''), b.favicon_url),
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
                screenshot_attempted_at = COALESCE(a.screenshot_attempted_at, b.screenshot_attempted_at),
                primary_source_kind = COALESCE(NULLIF(a.primary_source_kind,''), b.primary_source_kind),
                primary_source_ref = COALESCE(NULLIF(a.primary_source_ref,''), b.primary_source_ref),
                source_count = GREATEST(a.source_count, b.source_count),
                quality = CASE WHEN a.quality = 'ok' OR b.quality = 'ok' THEN 'ok' ELSE a.quality END,
                quality_reason = CASE WHEN a.quality = 'ok' OR b.quality = 'ok' THEN NULL
                                      ELSE COALESCE(NULLIF(a.quality_reason,''), b.quality_reason) END,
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

            UPDATE assets a SET
                source_count = GREATEST(
                    1,
                    (SELECT count(DISTINCT p.source_kind) FROM asset_provenance p WHERE p.asset_id = a.id)
                ),
                primary_source_kind = COALESCE((
                    SELECT p.source_kind FROM asset_provenance p
                    WHERE p.asset_id = a.id
                    ORDER BY CASE p.source_kind
                                 WHEN 'manual' THEN 100
                                 WHEN 'scan' THEN 80
                                 WHEN 'agent' THEN 60
                                 WHEN 'fofa' THEN 40
                                 WHEN 'scopesentry' THEN 35
                                 WHEN 'import' THEN 30
                                 WHEN 'system' THEN 20
                                 ELSE 0 END DESC,
                             p.retrieved_at DESC, p.id DESC
                    LIMIT 1
                ), a.primary_source_kind),
                primary_source_ref = COALESCE((
                    SELECT p.source_ref FROM asset_provenance p
                    WHERE p.asset_id = a.id
                    ORDER BY CASE p.source_kind
                                 WHEN 'manual' THEN 100
                                 WHEN 'scan' THEN 80
                                 WHEN 'agent' THEN 60
                                 WHEN 'fofa' THEN 40
                                 WHEN 'scopesentry' THEN 35
                                 WHEN 'import' THEN 30
                                 WHEN 'system' THEN 20
                                 ELSE 0 END DESC,
                             p.retrieved_at DESC, p.id DESC
                    LIMIT 1
                ), a.primary_source_ref)
            WHERE a.id = keeper;

            merged := merged + 1;
        END LOOP;
    END LOOP;
    RETURN merged;
END
$$;

-- Repair the denormalised source count for rows whose provenance was already
-- consolidated before this migration (no-op where the values are correct).
UPDATE assets a SET
    source_count = GREATEST(
        1,
        (SELECT count(DISTINCT p.source_kind) FROM asset_provenance p WHERE p.asset_id = a.id)
    )
WHERE EXISTS (SELECT 1 FROM asset_provenance p WHERE p.asset_id = a.id)
  AND a.source_count IS DISTINCT FROM GREATEST(
        1,
        (SELECT count(DISTINCT p.source_kind) FROM asset_provenance p WHERE p.asset_id = a.id)
  );
