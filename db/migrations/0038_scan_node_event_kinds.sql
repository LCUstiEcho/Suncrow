-- Extend scan node events with the operator label update and the distinct
-- heartbeat-timeout transition emitted by the scanner reaper.

ALTER TABLE scan_node_events DROP CONSTRAINT IF EXISTS scan_node_events_event_check;

ALTER TABLE scan_node_events
    ADD CONSTRAINT scan_node_events_event_check
    CHECK (event IN (
        'registered','heartbeat_timeout','recovered','self_fenced','instance_superseded',
        'drain_started','drained','maintenance_started','maintenance_finished',
        'disabled','enabled','lease_expired','orphan_cleaned',
        'stale_result_rejected','token_rotated','decommissioned',
        'labels_updated','offline'
    ));
