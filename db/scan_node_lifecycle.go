package db

import (
	"database/sql"
	"errors"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	// ErrScanNodeUpgradeInProgress means a claimed upgrade must finish (or be
	// expired) before another command can be queued.
	ErrScanNodeUpgradeInProgress = errors.New("scan node upgrade already in progress")
	// ErrScanNodeUpgradeLocal means the built-in node is upgraded by rebuilding
	// the deployment image, not by a remote image pull.
	ErrScanNodeUpgradeLocal = errors.New("local scan node is upgraded by the deploy script")
	// ErrScanNodeCommandNotFound is returned for an unknown command id.
	ErrScanNodeCommandNotFound = errors.New("scan node command not found")
)

const nodeCommandCols = `id, node_id, kind, target_version, image, image_digest,
       status, requested_by, error, created_at, claimed_at, finished_at`

func loadNodeCommand(sc interface{ Scan(...any) error }) (*scan.NodeCommand, error) {
	var (
		cmd        scan.NodeCommand
		claimedAt  sql.NullTime
		finishedAt sql.NullTime
	)
	if err := sc.Scan(&cmd.ID, &cmd.NodeID, &cmd.Kind, &cmd.TargetVersion, &cmd.Image,
		&cmd.ImageDigest, &cmd.Status, &cmd.RequestedBy, &cmd.Error, &cmd.CreatedAt,
		&claimedAt, &finishedAt); err != nil {
		return nil, err
	}
	cmd.ClaimedAt = nullTimePtr(claimedAt)
	cmd.FinishedAt = nullTimePtr(finishedAt)
	return &cmd, nil
}

// QueueScanNodeUpgrade drains a remote node and queues one idempotent upgrade
// command. The command is only delivered after every active lease is gone.
func (s *ScanStore) QueueScanNodeUpgrade(nodeID int64, targetVersion, image, imageDigest, requestedBy string) (*scan.NodeCommand, bool, error) {
	return s.queueScanNodeUpgrade(nodeID, targetVersion, image, imageDigest, requestedBy,
		scan.NodeDesiredDraining, "operator queued a pinned image upgrade", false, 0)
}

// QueueAutomaticScanNodeUpgrade queues an upgrade only while the remote node is
// active, online and has no leased/running work. It enters maintenance before
// returning so the next claim poll cannot race the upgrade. cooldown suppresses
// an automatic retry loop after a failed or already-completed attempt.
func (s *ScanStore) QueueAutomaticScanNodeUpgrade(nodeID int64, targetVersion, image, imageDigest string, cooldown time.Duration) (*scan.NodeCommand, bool, error) {
	return s.queueScanNodeUpgrade(nodeID, targetVersion, image, imageDigest,
		scan.NodeAutoUpgradeRequester, scan.NodeDesiredMaintenance,
		"automatic upgrade queued while the node was idle", true, cooldown)
}

func (s *ScanStore) queueScanNodeUpgrade(nodeID int64, targetVersion, image, imageDigest, requestedBy, holdState, eventReason string, requireIdle bool, cooldown time.Duration) (*scan.NodeCommand, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind, desired, status string
	var deleted sql.NullTime
	if err := tx.QueryRow(`SELECT kind, desired_state, status, deleted_at FROM scan_nodes WHERE id=$1 FOR UPDATE`, nodeID).
		Scan(&kind, &desired, &status, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrScanNodeNotFound
		}
		return nil, false, err
	}
	if deleted.Valid {
		return nil, false, ErrScanNodeNotFound
	}
	if kind == scan.NodeKindLocal {
		return nil, false, ErrScanNodeUpgradeLocal
	}
	if requireIdle {
		if desired != scan.NodeDesiredActive ||
			(status != scan.NodeStatusOnline && status != scan.NodeStatusDegraded) {
			return nil, false, tx.Commit()
		}
		var active int
		if err := tx.QueryRow(`
SELECT count(*) FROM scan_work_items
WHERE lease_node_id=$1 AND state IN ('leased','running')`, nodeID).Scan(&active); err != nil {
			return nil, false, err
		}
		if active > 0 {
			return nil, false, tx.Commit()
		}
		if cooldown > 0 {
			var lastFinished sql.NullTime
			var lastTarget, lastDigest string
			err := tx.QueryRow(`
SELECT finished_at, target_version, image_digest FROM scan_node_commands
WHERE node_id=$1 AND kind='upgrade' AND status IN ('succeeded','failed')
ORDER BY id DESC LIMIT 1`, nodeID).Scan(&lastFinished, &lastTarget, &lastDigest)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, false, err
			}
			// The cooldown exists to stop one bad image from looping, not to
			// delay a rebuilt image or a newer control-plane release. Only a
			// recent attempt at the same version *and* digest is suppressed.
			if lastFinished.Valid && lastTarget == targetVersion && lastDigest == imageDigest &&
				time.Since(lastFinished.Time) < cooldown {
				return nil, false, tx.Commit()
			}
		}
	}

	if existing, err := loadNodeCommand(tx.QueryRow(`
SELECT `+nodeCommandCols+`
FROM scan_node_commands
WHERE node_id=$1 AND kind='upgrade' AND status IN ('pending','claimed')
ORDER BY id DESC LIMIT 1
FOR UPDATE`, nodeID)); err == nil {
		if existing.Status == scan.NodeCommandClaimed {
			if requireIdle {
				return nil, false, tx.Commit()
			}
			return nil, false, ErrScanNodeUpgradeInProgress
		}
		if _, err := tx.Exec(`
UPDATE scan_node_commands
SET target_version=$1, image=$2, image_digest=$3, requested_by=$4
WHERE id=$5`, targetVersion, image, imageDigest, requestedBy, existing.ID); err != nil {
			return nil, false, err
		}
		existing.TargetVersion = targetVersion
		existing.Image = image
		existing.ImageDigest = imageDigest
		existing.RequestedBy = requestedBy
		if _, err := tx.Exec(`
UPDATE scan_nodes SET desired_state=$2,
    drained_at=COALESCE(drained_at, now())
WHERE id=$1`, nodeID, holdState); err != nil {
			return nil, false, err
		}
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return existing, false, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	cmd, err := loadNodeCommand(tx.QueryRow(`
INSERT INTO scan_node_commands(node_id, kind, target_version, image, image_digest,
                               status, requested_by, resume_state)
VALUES ($1,'upgrade',$2,$3,$4,'pending',$5,$6)
RETURNING `+nodeCommandCols, nodeID, targetVersion, image, imageDigest, requestedBy, desired))
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec(`
UPDATE scan_nodes SET desired_state=$2,
    drained_at=COALESCE(drained_at, now())
WHERE id=$1`, nodeID, holdState); err != nil {
		return nil, false, err
	}
	if err := insertNodeEvent(tx, nodeID, "upgrade_queued", eventReason); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return cmd, true, nil
}

// ClaimScanNodeCommands returns at most one upgrade command once the node has
// drained. It is called from the authenticated heartbeat path.
func (s *ScanStore) ClaimScanNodeCommands(nodeID int64, instanceID string) ([]scan.NodeCommand, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := ensureNodeInstanceTx(tx, nodeID, instanceID); err != nil {
		return nil, err
	}
	var desired string
	if err := tx.QueryRow(`SELECT desired_state FROM scan_nodes WHERE id=$1 FOR UPDATE`, nodeID).Scan(&desired); err != nil {
		return nil, err
	}
	if desired != scan.NodeDesiredDraining && desired != scan.NodeDesiredMaintenance {
		return nil, tx.Commit()
	}
	var active int
	if err := tx.QueryRow(`
SELECT count(*) FROM scan_work_items
WHERE lease_node_id=$1 AND state IN ('leased','running')`, nodeID).Scan(&active); err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, tx.Commit()
	}
	cmd, err := loadNodeCommand(tx.QueryRow(`
UPDATE scan_node_commands
SET status='claimed', claimed_at=now()
WHERE id = (
    SELECT id FROM scan_node_commands
    WHERE node_id=$1 AND kind='upgrade' AND status='pending'
    ORDER BY id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING `+nodeCommandCols, nodeID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if desired == scan.NodeDesiredDraining {
		if _, err := tx.Exec(`UPDATE scan_nodes SET desired_state='maintenance' WHERE id=$1`, nodeID); err != nil {
			return nil, err
		}
		if err := insertNodeEvent(tx, nodeID, "maintenance_started", "upgrade claimed; node will resume automatically after the new build reports back"); err != nil {
			return nil, err
		}
	}
	if err := insertNodeEvent(tx, nodeID, "upgrade_claimed", "node claimed the queued upgrade"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return []scan.NodeCommand{*cmd}, nil
}

// CompleteScanNodeCommand records a node-reported result. Success is normally
// confirmed by the next heartbeat reporting the target version; this path
// exists so a failed pull/start is visible immediately.
func (s *ScanStore) CompleteScanNodeCommand(nodeID, commandID int64, status, errMsg string) (*scan.NodeCommand, error) {
	if status != scan.NodeCommandSucceeded && status != scan.NodeCommandFailed {
		return nil, errors.New("command result status must be succeeded or failed")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var currentStatus, resume string
	var finished sql.NullTime
	if err := tx.QueryRow(`
SELECT status, resume_state, finished_at FROM scan_node_commands
WHERE id=$1 AND node_id=$2 FOR UPDATE`, commandID, nodeID).
		Scan(&currentStatus, &resume, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScanNodeCommandNotFound
		}
		return nil, err
	}
	if finished.Valid {
		cmd, err := loadNodeCommand(tx.QueryRow(`SELECT `+nodeCommandCols+` FROM scan_node_commands WHERE id=$1`, commandID))
		if err != nil {
			return nil, err
		}
		return cmd, tx.Commit()
	}
	if _, err := tx.Exec(`
UPDATE scan_node_commands SET status=$1, error=$2, finished_at=now() WHERE id=$3`,
		status, errMsg, commandID); err != nil {
		return nil, err
	}
	event := "upgrade_succeeded"
	reason := "node reported the upgrade completed"
	if status == scan.NodeCommandFailed {
		event = "upgrade_failed"
		reason = "node reported the upgrade failed"
		if errMsg != "" {
			reason += ": " + errMsg
		}
	}
	if err := insertNodeEvent(tx, nodeID, event, reason); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE scan_nodes SET desired_state=$1 WHERE id=$2`, resume, nodeID); err != nil {
		return nil, err
	}
	cmd, err := loadNodeCommand(tx.QueryRow(`SELECT `+nodeCommandCols+` FROM scan_node_commands WHERE id=$1`, commandID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// LatestScanNodeCommands returns the newest command per node for list rendering.
func (s *ScanStore) LatestScanNodeCommands(nodeIDs []int64) (map[int64]scan.NodeCommand, error) {
	out := map[int64]scan.NodeCommand{}
	if len(nodeIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT DISTINCT ON (node_id) `+nodeCommandCols+`
FROM scan_node_commands
WHERE node_id = ANY($1::bigint[])
ORDER BY node_id, id DESC`, nodeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		cmd, err := loadNodeCommand(rows)
		if err != nil {
			return nil, err
		}
		out[cmd.NodeID] = *cmd
	}
	return out, rows.Err()
}

// ListScanNodeCommands returns recent command history for one node.
func (s *ScanStore) ListScanNodeCommands(nodeID int64, limit int) ([]scan.NodeCommand, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`
SELECT `+nodeCommandCols+`
FROM scan_node_commands WHERE node_id=$1 ORDER BY id DESC LIMIT $2`, nodeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.NodeCommand{}
	for rows.Next() {
		cmd, err := loadNodeCommand(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cmd)
	}
	return out, rows.Err()
}

// ExpireScanNodeCommands fails claimed upgrades that never produced a new
// heartbeat and restores the node's pre-upgrade desired state.
func (s *ScanStore) ExpireScanNodeCommands(age time.Duration) ([]scan.NodeCommand, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`
UPDATE scan_node_commands
SET status='failed', error='upgrade did not complete before timeout', finished_at=now()
WHERE kind='upgrade' AND status='claimed' AND claimed_at < now() - ($1 * interval '1 second')
RETURNING `+nodeCommandCols, age.Seconds())
	if err != nil {
		return nil, err
	}
	var out []scan.NodeCommand
	for rows.Next() {
		cmd, err := loadNodeCommand(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *cmd)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, cmd := range out {
		var resume string
		if err := tx.QueryRow(`SELECT resume_state FROM scan_node_commands WHERE id=$1`, cmd.ID).Scan(&resume); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE scan_nodes SET desired_state=$1 WHERE id=$2 AND deleted_at IS NULL`, resume, cmd.NodeID); err != nil {
			return nil, err
		}
		if err := insertNodeEvent(tx, cmd.NodeID, "upgrade_failed", "upgrade timed out without a new heartbeat"); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// finishNodeUpgradeTx confirms an upgrade when the first heartbeat from the
// replacement process reports the target version.
func finishNodeUpgradeTx(tx *sql.Tx, nodeID int64, version string) error {
	rows, err := tx.Query(`
SELECT `+nodeCommandCols+`, resume_state
FROM scan_node_commands
WHERE node_id=$1 AND kind='upgrade' AND status IN ('pending','claimed')
FOR UPDATE`, nodeID)
	if err != nil {
		return err
	}
	type open struct {
		cmd    scan.NodeCommand
		resume string
	}
	var items []open
	for rows.Next() {
		var (
			cmd        scan.NodeCommand
			claimedAt  sql.NullTime
			finishedAt sql.NullTime
			resume     string
		)
		if err := rows.Scan(&cmd.ID, &cmd.NodeID, &cmd.Kind, &cmd.TargetVersion, &cmd.Image,
			&cmd.ImageDigest, &cmd.Status, &cmd.RequestedBy, &cmd.Error, &cmd.CreatedAt,
			&claimedAt, &finishedAt, &resume); err != nil {
			rows.Close()
			return err
		}
		items = append(items, open{cmd: cmd, resume: resume})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range items {
		if scan.NormalizeNodeVersion(item.cmd.TargetVersion) != scan.NormalizeNodeVersion(version) {
			continue
		}
		if _, err := tx.Exec(`
UPDATE scan_node_commands SET status='succeeded', error='', finished_at=now()
WHERE id=$1`, item.cmd.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE scan_nodes SET desired_state=$1 WHERE id=$2`, item.resume, nodeID); err != nil {
			return err
		}
		if err := insertNodeEvent(tx, nodeID, "upgrade_succeeded", "replacement node reported the target version"); err != nil {
			return err
		}
	}
	return nil
}

// UpsertScanNodeAlert opens or refreshes a deduplicated node alert. created is
// true only when a new episode starts, which keeps notification delivery to one
// message per episode.
func (s *ScanStore) UpsertScanNodeAlert(nodeID int64, kind, detail string) (bool, time.Time, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, time.Time{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	var firstSeen time.Time
	var resolved sql.NullTime
	err = tx.QueryRow(`
SELECT first_seen, resolved_at FROM scan_node_alerts
WHERE node_id=$1 AND kind=$2 FOR UPDATE`, nodeID, kind).Scan(&firstSeen, &resolved)
	created := false
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRow(`
INSERT INTO scan_node_alerts(node_id, kind, detail) VALUES ($1,$2,$3)
RETURNING first_seen`, nodeID, kind, detail).Scan(&firstSeen); err != nil {
			return false, time.Time{}, err
		}
		created = true
	case err != nil:
		return false, time.Time{}, err
	default:
		// A resolved alert that reappears is a new episode: reset first_seen so
		// the notification dedupe key changes and operators are paged again.
		if err := tx.QueryRow(`
UPDATE scan_node_alerts
SET active=true,
    first_seen=CASE WHEN resolved_at IS NULL THEN first_seen ELSE now() END,
    detail=$3, last_seen=now(), resolved_at=NULL
WHERE node_id=$1 AND kind=$2
RETURNING first_seen`, nodeID, kind, detail).Scan(&firstSeen); err != nil {
			return false, time.Time{}, err
		}
		created = resolved.Valid
	}
	if err := tx.Commit(); err != nil {
		return false, time.Time{}, err
	}
	return created, firstSeen, nil
}

// ResolveScanNodeAlert closes an active alert. It returns true only on the
// transition so the caller can append exactly one recovery event.
func (s *ScanStore) ResolveScanNodeAlert(nodeID int64, kind string) (bool, error) {
	res, err := s.db.Exec(`
UPDATE scan_node_alerts SET active=false, resolved_at=now()
WHERE node_id=$1 AND kind=$2 AND active`, nodeID, kind)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// AddScanNodeEvent appends one lifecycle event. Callers use it for computed
// health transitions (drift, resource pressure) that are not written by a
// mutation transaction.
func (s *ScanStore) AddScanNodeEvent(nodeID int64, event, reason string) error {
	_, err := s.db.Exec(`
INSERT INTO scan_node_events(node_id, event, reason, payload)
VALUES ($1,$2,$3,'{}'::jsonb)`, nodeID, event, reason)
	return err
}
