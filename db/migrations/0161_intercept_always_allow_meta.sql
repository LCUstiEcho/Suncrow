-- Always-allow rule provenance and lifecycle. Source is empty for seed and
-- manually created rules; the always-allow endpoint writes 'always-allow'.
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT '';
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ;
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

-- last_used_at is usage telemetry, not a policy change: exclude it from the
-- version trigger's "did anything change" comparison so touching a rule does
-- not advance policy_revision or create a new snapshot.
CREATE OR REPLACE FUNCTION intercept_rule_version_audit() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE
    rev        BIGINT;
    ver_id     BIGINT;
    change     TEXT;
    actor_val  TEXT := COALESCE(NULLIF(current_setting('suncrow.actor', true), ''), 'system');
    reason_val TEXT := COALESCE(current_setting('suncrow.reason', true), '');
    ignore_cols TEXT := 'updated_at,version,version_id,last_used_at';
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.version := 1;
        change := 'create';
    ELSIF TG_OP = 'UPDATE' THEN
        IF (to_jsonb(NEW) - ARRAY['updated_at','version','version_id','last_used_at']) IS NOT DISTINCT FROM
           (to_jsonb(OLD) - ARRAY['updated_at','version','version_id','last_used_at']) THEN
            RETURN NEW;
        END IF;
        NEW.version := OLD.version + 1;
        change := 'update';
        IF (to_jsonb(NEW) - ARRAY['updated_at','version','version_id','last_used_at','enabled']) IS NOT DISTINCT FROM
           (to_jsonb(OLD) - ARRAY['updated_at','version','version_id','last_used_at','enabled']) THEN
            change := 'toggle';
        ELSIF (to_jsonb(NEW) - ARRAY['updated_at','version','version_id','last_used_at','repeatable']) IS NOT DISTINCT FROM
              (to_jsonb(OLD) - ARRAY['updated_at','version','version_id','last_used_at','repeatable']) THEN
            change := 'repeatable';
        END IF;
    ELSE
        change := 'delete';
    END IF;

    UPDATE intercept_policy_state
       SET revision = revision + 1, updated_at = NOW()
     WHERE id = 1
    RETURNING revision INTO rev;
    IF rev IS NULL THEN
        INSERT INTO intercept_policy_state(id, revision) VALUES (1, 1)
        ON CONFLICT (id) DO UPDATE SET revision = intercept_policy_state.revision + 1, updated_at = NOW()
        RETURNING revision INTO rev;
    END IF;

    IF TG_OP = 'DELETE' THEN
        INSERT INTO intercept_rule_versions(rule_id, version, policy_revision, event, actor, reason, snapshot)
        VALUES (OLD.id, OLD.version, rev, change, actor_val, reason_val, to_jsonb(OLD));
        RETURN OLD;
    END IF;

    INSERT INTO intercept_rule_versions(rule_id, version, policy_revision, event, actor, reason, snapshot)
    VALUES (NEW.id, NEW.version, rev, change, actor_val, reason_val, to_jsonb(NEW))
    RETURNING id INTO ver_id;
    NEW.version_id := ver_id;
    RETURN NEW;
END;
$$;
