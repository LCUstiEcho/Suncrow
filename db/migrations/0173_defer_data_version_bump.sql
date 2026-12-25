-- Stop long write transactions from locking every other writer.
--
-- trg_suncrow_data_version used to run bump_data_version() as an AFTER
-- STATEMENT trigger: the first write of any versioned table took the single
-- data_versions(scope='global') row lock and held it until commit. A long task
-- creation (company asset fan-out) therefore blocked unrelated writers such as
-- the runner reaper and the finding-case reporter, timed them out, and formed
-- lock cycles (40P01 deadlocks) whenever another transaction already held a
-- row the long transaction needed later.
--
-- The bump now runs once per transaction at commit time as a DEFERRABLE
-- constraint trigger, so the global row lock is taken as the very last step of
-- the transaction and released immediately. A transaction-local flag keeps the
-- per-row deferred triggers from bumping more than once.

CREATE OR REPLACE FUNCTION bump_data_version() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('suncrow.data_version_bumped', true) = '1' THEN
        RETURN NULL;
    END IF;
    PERFORM set_config('suncrow.data_version_bumped', '1', true);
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
    tbl TEXT;
BEGIN
    FOR tbl IN
        SELECT DISTINCT c.relname
        FROM pg_trigger t
        JOIN pg_class c ON c.oid = t.tgrelid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE NOT t.tgisinternal
          AND n.nspname = 'public'
          AND t.tgfoid = 'bump_data_version()'::regprocedure
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS trg_suncrow_data_version ON %I', tbl);
        EXECUTE format(
            'CREATE CONSTRAINT TRIGGER trg_suncrow_data_version '
            'AFTER INSERT OR UPDATE OR DELETE ON %I '
            'DEFERRABLE INITIALLY DEFERRED '
            'FOR EACH ROW EXECUTE FUNCTION bump_data_version()',
            tbl
        );
    END LOOP;
END;
$$;

-- asset_observations upserts and asset task fan-out updates share these tables
-- under concurrent transactions; the global version row was no longer allowed
-- to act as a cross-transaction lock.

CREATE OR REPLACE FUNCTION sync_task_asset_links() RETURNS trigger AS $$
DECLARE
    added BIGINT[];
    removed BIGINT[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO task_asset_links(task_id, asset_id, source, source_summary)
        SELECT task.id, NEW.id, 'system', 'auto-associated during task execution'
        FROM unnest(NEW.task_ids) AS requested(task_id)
        JOIN tasks task ON task.id=requested.task_id AND task.deleted_at IS NULL
        ON CONFLICT (task_id, asset_id) DO NOTHING;
        RETURN NEW;
    END IF;

    IF NEW.task_ids IS NOT DISTINCT FROM OLD.task_ids THEN
        RETURN NEW;
    END IF;

    -- Diff both directions once with a set operation. Testing every element
    -- of a thousand-plus array against the whole previous array (x = ANY(...))
    -- turned each asset update into millions of comparisons.
    added := ARRAY(
        SELECT x FROM unnest(COALESCE(NEW.task_ids, '{}'::bigint[])) AS x
        EXCEPT
        SELECT unnest(COALESCE(OLD.task_ids, '{}'::bigint[]))
    );
    IF COALESCE(array_length(added, 1), 0) > 0 THEN
        INSERT INTO task_asset_links(task_id, asset_id, source, source_summary)
        SELECT task.id, NEW.id, 'system', 'auto-associated during task execution'
        FROM unnest(added) AS requested(task_id)
        JOIN tasks task ON task.id=requested.task_id AND task.deleted_at IS NULL
        ON CONFLICT (task_id, asset_id) DO NOTHING;
    END IF;

    removed := ARRAY(
        SELECT x FROM unnest(COALESCE(OLD.task_ids, '{}'::bigint[])) AS x
        EXCEPT
        SELECT unnest(COALESCE(NEW.task_ids, '{}'::bigint[]))
    );
    IF COALESCE(array_length(removed, 1), 0) > 0 THEN
        DELETE FROM task_asset_links link
        WHERE link.asset_id=NEW.id AND link.task_id = ANY(removed);
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Task fan-out updates assets.task_ids only. Rewriting the mirrored asset_refs
-- row (and its own triggers) for every one of those updates dominated task
-- creation time, so skip the mirror when none of its source columns changed.
CREATE OR REPLACE FUNCTION sync_external_asset_ref() RETURNS TRIGGER AS $$
DECLARE
    target_scope BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE asset_refs
        SET local_id = NULL,
            archived_at = COALESCE(archived_at, now()),
            archive_reason = CASE
                WHEN archive_reason = '' THEN 'external asset deleted'
                ELSE archive_reason
            END,
            updated_at = now()
        WHERE plane = 'external'
          AND local_id = OLD.id
          AND kind = OLD.type;
        RETURN OLD;
    END IF;

    IF TG_OP = 'UPDATE'
       AND OLD.id IS NOT DISTINCT FROM NEW.id
       AND OLD.type IS NOT DISTINCT FROM NEW.type
       AND OLD.company_id IS NOT DISTINCT FROM NEW.company_id
       AND OLD.domain IS NOT DISTINCT FROM NEW.domain
       AND OLD.ip IS NOT DISTINCT FROM NEW.ip
       AND OLD.url IS NOT DISTINCT FROM NEW.url
       AND OLD.app_name IS NOT DISTINCT FROM NEW.app_name
       AND OLD.created_at IS NOT DISTINCT FROM NEW.created_at
       AND OLD.last_seen IS NOT DISTINCT FROM NEW.last_seen THEN
        RETURN NEW;
    END IF;

    IF NEW.company_id IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    ELSE
        INSERT INTO asset_owner_scopes(kind, company_id)
        VALUES ('company', NEW.company_id)
        ON CONFLICT (company_id) WHERE kind = 'company' DO NOTHING;
        SELECT id INTO target_scope
        FROM asset_owner_scopes
        WHERE kind = 'company' AND company_id = NEW.company_id;
    END IF;
    IF target_scope IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    END IF;

    IF TG_OP = 'UPDATE' AND OLD.id <> NEW.id THEN
        UPDATE asset_refs
        SET local_id = NULL,
            archived_at = COALESCE(archived_at, now()),
            archive_reason = CASE
                WHEN archive_reason = '' THEN 'external asset identity changed'
                ELSE archive_reason
            END,
            updated_at = now()
        WHERE plane = 'external'
          AND local_id = OLD.id
          AND kind = OLD.type;
    END IF;

    UPDATE asset_refs
    SET owner_scope_id = target_scope,
        kind = NEW.type,
        ref_key = 'asset:' || NEW.id::text,
        display_name = COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                                NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
        first_seen = LEAST(first_seen, NEW.created_at),
        last_seen = GREATEST(last_seen, NEW.last_seen),
        updated_at = now()
    WHERE plane = 'external' AND local_id = NEW.id;

    IF NOT FOUND THEN
        INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id,
                               display_name, first_seen, last_seen)
        VALUES (target_scope, 'external', NEW.type, 'asset:' || NEW.id::text, NEW.id,
                COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                         NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
                NEW.created_at, NEW.last_seen)
        ON CONFLICT (owner_scope_id, plane, kind, ref_key) DO UPDATE SET
            local_id = EXCLUDED.local_id,
            archived_at = NULL,
            archived_by = '',
            archive_reason = '',
            display_name = EXCLUDED.display_name,
            first_seen = LEAST(asset_refs.first_seen, EXCLUDED.first_seen),
            last_seen = GREATEST(asset_refs.last_seen, EXCLUDED.last_seen),
            updated_at = now();
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
