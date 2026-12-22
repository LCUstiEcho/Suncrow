-- Add the remote-optimized node placement mode. Schedules and jobs store the
-- same placement values, so both check constraints advance together.

ALTER TABLE scan_schedules DROP CONSTRAINT IF EXISTS scan_schedules_node_placement_check;
ALTER TABLE scan_schedules
    ADD CONSTRAINT scan_schedules_node_placement_check
    CHECK (node_placement IN ('local_only','local_first','auto','remote_optimized','pinned'));

ALTER TABLE scan_jobs DROP CONSTRAINT IF EXISTS scan_jobs_node_placement_check;
ALTER TABLE scan_jobs
    ADD CONSTRAINT scan_jobs_node_placement_check
    CHECK (node_placement IN ('local_only','local_first','auto','remote_optimized','pinned'));
