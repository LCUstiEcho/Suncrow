-- Scan node lifecycle: version drift, operator-triggered image upgrades and
-- deduplicated health alerts. A command is declarative (target image + digest);
-- the node never receives a shell command from the control plane.

CREATE TABLE IF NOT EXISTS scan_node_commands (
    id              BIGSERIAL PRIMARY KEY,
    node_id         BIGINT NOT NULL REFERENCES scan_nodes(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('upgrade')),
    target_version  TEXT NOT NULL DEFAULT '',
    image           TEXT NOT NULL DEFAULT '',
    image_digest    TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','claimed','succeeded','failed','cancelled')),
    requested_by    TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    resume_state    TEXT NOT NULL DEFAULT 'active'
                    CHECK (resume_state IN ('active','draining','maintenance','disabled')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    claimed_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ
);

-- At most one open command per node and kind. This makes repeated clicks
-- idempotent instead of flooding the heartbeat with duplicate upgrades.
CREATE UNIQUE INDEX IF NOT EXISTS uq_scan_node_commands_open
    ON scan_node_commands (node_id, kind)
    WHERE status IN ('pending','claimed');
CREATE INDEX IF NOT EXISTS idx_scan_node_commands_node
    ON scan_node_commands (node_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_scan_node_commands_claimed
    ON scan_node_commands (claimed_at)
    WHERE status = 'claimed';

CREATE TABLE IF NOT EXISTS scan_node_alerts (
    node_id      BIGINT NOT NULL REFERENCES scan_nodes(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL,
    active       BOOLEAN NOT NULL DEFAULT true,
    detail       TEXT NOT NULL DEFAULT '',
    first_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at  TIMESTAMPTZ,
    PRIMARY KEY (node_id, kind)
);

CREATE INDEX IF NOT EXISTS idx_scan_node_alerts_active
    ON scan_node_alerts (kind, last_seen DESC)
    WHERE active;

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
        'resource_pressure','resource_recovered'
    ));
