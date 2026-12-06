-- A remote task may only bind a runner owned by the same company. The
-- single-column FKs in 0042 prove existence; these composite FKs prove
-- ownership. Kept in a separate migration because 0042 is already applied.

ALTER TABLE runners DROP CONSTRAINT IF EXISTS runners_id_company_uq;
ALTER TABLE runners ADD CONSTRAINT runners_id_company_uq UNIQUE (id, company_id);

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_company_fk;
ALTER TABLE tasks ADD CONSTRAINT tasks_runner_company_fk
    FOREIGN KEY (runner_id, company_id) REFERENCES runners(id, company_id) ON DELETE RESTRICT;

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_runner_company_fk;
ALTER TABLE tasks ADD CONSTRAINT tasks_egress_runner_company_fk
    FOREIGN KEY (egress_runner_id, company_id) REFERENCES runners(id, company_id) ON DELETE RESTRICT;

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_runner_requires_company_ck;
ALTER TABLE tasks ADD CONSTRAINT tasks_runner_requires_company_ck
    CHECK (runner_id IS NULL OR company_id IS NOT NULL);

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_egress_runner_requires_company_ck;
ALTER TABLE tasks ADD CONSTRAINT tasks_egress_runner_requires_company_ck
    CHECK (egress_runner_id IS NULL OR company_id IS NOT NULL);
