-- Keep an external asset's asset_ref stable across type corrections while
-- retaining 0146's archive-on-delete history semantics.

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
