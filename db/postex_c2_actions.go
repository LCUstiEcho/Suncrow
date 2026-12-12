package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MarkPostexActionRunning records the provider task id returned by a beacon
// enqueue and schedules the first poll. It is idempotent for a dispatching or
// running action.
func (d *DB) MarkPostexActionRunning(ctx context.Context, id int64, externalTaskID string, nextPollAt time.Time) error {
	externalTaskID = strings.TrimSpace(externalTaskID)
	if externalTaskID == "" {
		return fmt.Errorf("%w: external task id is required", ErrPostexActionInvalid)
	}
	_, err := d.ExecContext(ctx, `
UPDATE postex_actions
SET status='running', external_task_id=$2, next_poll_at=$3,
    dispatch_lease_expires_at=NULL
WHERE id=$1 AND status IN ('dispatching','running')`, id, externalTaskID, nextPollAt)
	return err
}

// SetPostexActionNextPoll backs off a beacon poll without changing status.
func (d *DB) SetPostexActionNextPoll(ctx context.Context, id int64, next time.Time) error {
	_, err := d.ExecContext(ctx, `
UPDATE postex_actions
SET next_poll_at=$2, dispatch_lease_expires_at=NULL
WHERE id=$1 AND status IN ('running','cancelling')`, id, next)
	return err
}

// ClaimNextC2PollAction takes one due beacon poll. next_poll_at doubles as the
// short in-flight lease because the dispatcher must not wait for a beacon to
// check in; the poll handler writes the real next poll time when it returns.
// SKIP LOCKED serializes concurrent dispatchers without making a 2-minute
// dispatch lease suppress a poll that was due after a short sleep.
func (d *DB) ClaimNextC2PollAction(ctx context.Context) (*PostexAction, error) {
	var id int64
	err := d.QueryRowContext(ctx, `
WITH due AS (
    SELECT id FROM postex_actions
    WHERE status IN ('running','cancelling')
      AND network_path='provider'
      AND external_task_id <> ''
      AND next_poll_at IS NOT NULL
      AND next_poll_at <= now()
    ORDER BY next_poll_at, id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE postex_actions a
SET next_poll_at=now() + interval '2 minutes',
    dispatch_lease_expires_at=now() + interval '2 minutes'
FROM due
WHERE a.id=due.id
RETURNING a.id`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetPostexAction(ctx, id)
}

// FinishPostexActionBeacon? FinishPostexAction already covers running and
// cancelling. This helper only exists to make the call site explicit.
func (d *DB) FinishC2Action(ctx context.Context, id int64, status string, exitCode *int, preview, sha string, size int64, truncated bool, errText string, durationMS int64) error {
	return d.FinishPostexAction(ctx, id, status, exitCode, preview, sha, size, truncated, errText, durationMS)
}

// MarkC2SessionOffline is used when a provider is unhealthy. It never kills
// an implant and never rewrites history.
func (d *DB) MarkC2SessionOffline(ctx context.Context, providerID int64) error {
	if providerID <= 0 {
		return fmt.Errorf("%w: provider id is required", ErrC2ProviderInvalid)
	}
	_, err := d.ExecContext(ctx, `
UPDATE postex_sessions SET status='offline', updated_at=now()
WHERE c2_provider_id=$1 AND status IN ('active','idle','stale')`, providerID)
	return err
}
