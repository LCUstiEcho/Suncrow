-- A group task keeps tasks.company_id as its primary/owning company, but its
-- execution worker and egress tunnel may live in a different authorized
-- company (for example a subsidiary network reached through that subsidiary's
-- tunnel). Record the egress company explicitly instead of overloading the
-- primary company anchor, and keep ownership checks at the database level.

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS egress_company_id BIGINT;

UPDATE tasks
SET egress_company_id = company_id
WHERE egress_company_id IS NULL AND company_id IS NOT NULL;

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_company_fk;
ALTER TABLE tasks ADD CONSTRAINT tasks_egress_company_fk
    FOREIGN KEY (egress_company_id) REFERENCES companies(id) ON DELETE RESTRICT;

-- 0044 tied both bindings to tasks.company_id. Drop those checks; the trigger
-- below enforces the same company for worker and tunnel, but against the
-- explicit egress company instead of the task's primary company.
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_company_fk;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_runner_company_fk;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_egress_company_fk;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_runner_egress_company_fk;

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_requires_egress_company_ck;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_runner_requires_egress_company_ck;
ALTER TABLE tasks ADD CONSTRAINT tasks_runner_requires_egress_company_ck
    CHECK (runner_id IS NULL OR egress_company_id IS NOT NULL);
ALTER TABLE tasks ADD CONSTRAINT tasks_egress_runner_requires_egress_company_ck
    CHECK (egress_runner_id IS NULL OR egress_company_id IS NOT NULL);

-- Composite foreign keys would depend on runners_id_company_uq. Migration
-- 0023's replay test drops and recreates that constraint, so use triggers
-- instead: they enforce the same ownership rule without blocking 0044 from
-- re-running against an already-migrated database.
CREATE OR REPLACE FUNCTION enforce_task_egress_company() RETURNS trigger AS $$
DECLARE
    node_company BIGINT;
BEGIN
    IF NEW.runner_id IS NOT NULL THEN
        SELECT company_id INTO node_company FROM runners WHERE id = NEW.runner_id;
        IF node_company IS DISTINCT FROM NEW.egress_company_id THEN
            RAISE EXCEPTION 'task % worker % belongs to company %, not egress company %',
                NEW.id, NEW.runner_id, node_company, NEW.egress_company_id;
        END IF;
    END IF;
    IF NEW.egress_runner_id IS NOT NULL THEN
        SELECT company_id INTO node_company FROM runners WHERE id = NEW.egress_runner_id;
        IF node_company IS DISTINCT FROM NEW.egress_company_id THEN
            RAISE EXCEPTION 'task % tunnel % belongs to company %, not egress company %',
                NEW.id, NEW.egress_runner_id, node_company, NEW.egress_company_id;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_tasks_egress_company ON tasks;
CREATE TRIGGER trg_tasks_egress_company
    BEFORE INSERT OR UPDATE OF runner_id, egress_runner_id, egress_company_id
    ON tasks FOR EACH ROW EXECUTE FUNCTION enforce_task_egress_company();

-- The reservation is the executable authority for egress. Its company must
-- own both the worker bridge and the tunnel, so the application cannot pair
-- nodes from different companies even if a future caller bypasses preflight.
ALTER TABLE runner_egress_reservations
    DROP CONSTRAINT IF EXISTS runner_egress_reservations_worker_company_fk;
ALTER TABLE runner_egress_reservations
    DROP CONSTRAINT IF EXISTS runner_egress_reservations_tunnel_company_fk;

CREATE OR REPLACE FUNCTION enforce_reservation_egress_company() RETURNS trigger AS $$
DECLARE
    node_company BIGINT;
BEGIN
    IF NEW.worker_runner_id IS NOT NULL THEN
        SELECT company_id INTO node_company FROM runners WHERE id = NEW.worker_runner_id;
        IF node_company IS DISTINCT FROM NEW.company_id THEN
            RAISE EXCEPTION 'reservation % worker % belongs to company %, not %',
                NEW.reservation_id, NEW.worker_runner_id, node_company, NEW.company_id;
        END IF;
    END IF;
    SELECT company_id INTO node_company FROM runners WHERE id = NEW.tunnel_runner_id;
    IF node_company IS DISTINCT FROM NEW.company_id THEN
        RAISE EXCEPTION 'reservation % tunnel % belongs to company %, not %',
            NEW.reservation_id, NEW.tunnel_runner_id, node_company, NEW.company_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_reservation_egress_company ON runner_egress_reservations;
CREATE TRIGGER trg_reservation_egress_company
    BEFORE INSERT OR UPDATE OF worker_runner_id, tunnel_runner_id, company_id
    ON runner_egress_reservations
    FOR EACH ROW EXECUTE FUNCTION enforce_reservation_egress_company();
