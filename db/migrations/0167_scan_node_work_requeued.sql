-- A replacement scan-node instance returns work held by the instance it
-- replaced straight to the queue (every deploy recreates the built-in node).
-- Record that on the node timeline alongside the existing lifecycle events.
ALTER TABLE scan_node_events DROP CONSTRAINT IF EXISTS scan_node_events_event_check;
ALTER TABLE scan_node_events
    ADD CONSTRAINT scan_node_events_event_check
    CHECK (event IN (
        'registered','heartbeat_timeout','recovered','self_fenced','instance_superseded',
        'drain_started','drained','maintenance_started','maintenance_finished',
        'disabled','enabled','lease_expired','orphan_cleaned',
        'stale_result_rejected','token_rotated','decommissioned',
        'labels_updated','offline',
        'version_drift','version_recovered',
        'upgrade_queued','upgrade_claimed','upgrade_succeeded','upgrade_failed',
        'resource_pressure','resource_recovered',
        'work_requeued'
    ));
