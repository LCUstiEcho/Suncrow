-- Monotonic data versions let read models and client caches invalidate together
-- after any mutation that changes a list, aggregate, tree or decision summary.

CREATE TABLE IF NOT EXISTS data_versions (
    scope      TEXT PRIMARY KEY,
    version    BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO data_versions(scope, version)
VALUES ('global', 0)
ON CONFLICT (scope) DO NOTHING;

CREATE OR REPLACE FUNCTION bump_data_version() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO data_versions(scope, version, updated_at)
    VALUES ('global', 1, now())
    ON CONFLICT (scope) DO UPDATE
    SET version = data_versions.version + 1,
        updated_at = now();
    RETURN NULL;
END;
$$;

DO $$
DECLARE
    table_name TEXT;
BEGIN
    FOREACH table_name IN ARRAY ARRAY[
        'findings',
        'finding_asset_refs',
        'finding_retests',
        'asset_refs',
        'assets',
        'asset_provenance',
        'asset_observations',
        'asset_plane_sources',
        'risk_intel_matches',
        'risk_intel_finding_links',
        'company_asset_snapshots',
        'tasks',
        'scan_jobs',
        'companies',
        'company_scope',
        'company_authorizations'
    ]
    LOOP
        IF to_regclass('public.' || table_name) IS NOT NULL THEN
            EXECUTE format('DROP TRIGGER IF EXISTS trg_suncrow_data_version ON %I', table_name);
            EXECUTE format(
                'CREATE TRIGGER trg_suncrow_data_version AFTER INSERT OR UPDATE OR DELETE ON %I '
                'FOR EACH STATEMENT EXECUTE FUNCTION bump_data_version()',
                table_name
            );
        END IF;
    END LOOP;
END;
$$;
