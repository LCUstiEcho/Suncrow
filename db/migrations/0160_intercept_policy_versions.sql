-- Policy revision and append-only rule version history.
--
-- Every INSERT/UPDATE/DELETE on intercept_rules advances intercept_policy_state
-- and writes a snapshot, so seed, hardening, migration and Web API writes all
-- share one audit boundary. The trigger is the authority; callers may set the
-- local settings suncrow.actor / suncrow.reason to attribute a change.

CREATE TABLE IF NOT EXISTS intercept_policy_state (
    id         SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision   BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO intercept_policy_state(id, revision) VALUES (1, 0)
ON CONFLICT (id) DO NOTHING;

ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE intercept_rules ADD COLUMN IF NOT EXISTS version_id BIGINT;

CREATE TABLE IF NOT EXISTS intercept_rule_versions (
    id              BIGSERIAL PRIMARY KEY,
    rule_id         BIGINT NOT NULL,
    version         INTEGER NOT NULL,
    policy_revision BIGINT NOT NULL,
    event           TEXT NOT NULL,
    actor           TEXT NOT NULL DEFAULT '',
    reason          TEXT NOT NULL DEFAULT '',
    snapshot        JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_intercept_rule_versions_rule
    ON intercept_rule_versions(rule_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_intercept_rule_versions_revision
    ON intercept_rule_versions(policy_revision);

-- Pending requests record the policy revision and rule version they were
-- raised under. A decision made after either changed is stale and must be
-- raised again instead of releasing execution under a different policy.
ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS rule_version_id BIGINT;
ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS rule_version INTEGER;
ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS policy_revision BIGINT;
CREATE INDEX IF NOT EXISTS idx_intercept_pending_policy_revision
    ON intercept_pending(policy_revision);

CREATE OR REPLACE FUNCTION intercept_rule_version_audit() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE
    rev       BIGINT;
    ver_id    BIGINT;
    change    TEXT;
    actor_val TEXT := COALESCE(NULLIF(current_setting('suncrow.actor', true), ''), 'system');
    reason_val TEXT := COALESCE(current_setting('suncrow.reason', true), '');
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.version := 1;
        change := 'create';
    ELSIF TG_OP = 'UPDATE' THEN
        IF (to_jsonb(NEW) - 'updated_at' - 'version' - 'version_id') IS NOT DISTINCT FROM
           (to_jsonb(OLD) - 'updated_at' - 'version' - 'version_id') THEN
            RETURN NEW;
        END IF;
        NEW.version := OLD.version + 1;
        change := 'update';
        IF (to_jsonb(NEW) - 'updated_at' - 'version' - 'version_id' - 'enabled') IS NOT DISTINCT FROM
           (to_jsonb(OLD) - 'updated_at' - 'version' - 'version_id' - 'enabled') THEN
            change := 'toggle';
        ELSIF (to_jsonb(NEW) - 'updated_at' - 'version' - 'version_id' - 'repeatable') IS NOT DISTINCT FROM
              (to_jsonb(OLD) - 'updated_at' - 'version' - 'version_id' - 'repeatable') THEN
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

DROP TRIGGER IF EXISTS trg_intercept_rule_version_audit ON intercept_rules;
CREATE TRIGGER trg_intercept_rule_version_audit
    BEFORE INSERT OR UPDATE OR DELETE ON intercept_rules
    FOR EACH ROW EXECUTE FUNCTION intercept_rule_version_audit();

-- Baseline backfill: one snapshot for the pre-existing rule set. The UPDATE
-- sets only version_id, which the trigger ignores as a no-op.
DO $$
DECLARE rev BIGINT;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM intercept_rule_versions) THEN
        UPDATE intercept_policy_state
           SET revision = revision + 1, updated_at = NOW()
         WHERE id = 1
        RETURNING revision INTO rev;
        INSERT INTO intercept_rule_versions(rule_id, version, policy_revision, event, actor, reason, snapshot)
        SELECT id, version, rev, 'create', 'migration', 'baseline backfill', to_jsonb(r)
          FROM intercept_rules r;
        UPDATE intercept_rules r
           SET version_id = v.id
          FROM intercept_rule_versions v
         WHERE v.rule_id = r.id AND v.version = r.version AND v.policy_revision = rev;
    END IF;

    -- Existing pending rows were raised under the baseline policy; bind them
    -- to it so an operator decision remains valid until the next change.
    UPDATE intercept_pending p
       SET policy_revision = (SELECT revision FROM intercept_policy_state WHERE id = 1),
           rule_version_id = r.version_id,
           rule_version = r.version
      FROM intercept_rules r
     WHERE p.rule_id = r.id AND p.status = 'pending' AND p.policy_revision IS NULL;
END;
$$;
