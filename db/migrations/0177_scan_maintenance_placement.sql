-- Built-in maintenance workflows create normal scan jobs, so they can honour
-- the same node placement policies as operator-created schedules. Existing
-- rows stay on 'auto', preserving the previous behaviour.
ALTER TABLE scan_maintenance_schedules
    ADD COLUMN IF NOT EXISTS node_placement TEXT NOT NULL DEFAULT 'auto',
    ADD COLUMN IF NOT EXISTS pinned_node_id BIGINT,
    ADD COLUMN IF NOT EXISTS allow_remote_overflow BOOLEAN NOT NULL DEFAULT false;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'scan_maintenance_schedules_node_placement_check'
    ) THEN
        ALTER TABLE scan_maintenance_schedules
            ADD CONSTRAINT scan_maintenance_schedules_node_placement_check
            CHECK (node_placement IN ('local_only','local_first','auto','remote_optimized','pinned'));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'scan_maintenance_schedules_pinned_node_check'
    ) THEN
        ALTER TABLE scan_maintenance_schedules
            ADD CONSTRAINT scan_maintenance_schedules_pinned_node_check
            CHECK ((node_placement = 'pinned') = (pinned_node_id IS NOT NULL));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'scan_maintenance_schedules_overflow_check'
    ) THEN
        ALTER TABLE scan_maintenance_schedules
            ADD CONSTRAINT scan_maintenance_schedules_overflow_check
            CHECK (allow_remote_overflow = false OR node_placement = 'local_first');
    END IF;
END $$;
