package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var ErrPendingLimit = errors.New("pending approval limit exceeded")

const (
	defaultPendingMaxPerScope    = 100
	defaultPendingMaxGlobal      = 1000
	defaultPendingRatePerMinute  = 120
	pendingAdmissionLockClass    = 742001
	pendingAdmissionGlobalLockID = 1
)

type pendingLimits struct {
	perScope  int
	global    int
	perMinute int
}

type pendingScope struct {
	taskID    string
	convID    int64
	agentName string
}

func (s pendingScope) label() string {
	if strings.TrimSpace(s.taskID) != "" {
		return "task:" + strings.TrimSpace(s.taskID)
	}
	if s.convID != 0 {
		return "conv:" + strconv.FormatInt(s.convID, 10)
	}
	if strings.TrimSpace(s.agentName) != "" {
		return "agent:" + strings.TrimSpace(s.agentName)
	}
	return "unscoped"
}

// PendingLimitError explains why a new pending approval was not admitted.
// It intentionally carries no tool input.
type PendingLimitError struct {
	Kind          string `json:"kind"`
	Scope         string `json:"scope"`
	Current       int    `json:"current"`
	Limit         int    `json:"limit"`
	RetryAfterSec int    `json:"retry_after_seconds,omitempty"`
}

func (e *PendingLimitError) Error() string {
	switch e.Kind {
	case "rate":
		return fmt.Sprintf("pending approval creation rate exceeded for %s (%d per minute); retry in %d seconds",
			e.Scope, e.Limit, e.RetryAfterSec)
	case "scope_queue":
		return fmt.Sprintf("pending approval queue is full for %s (%d/%d); wait for existing approvals to be resolved",
			e.Scope, e.Current, e.Limit)
	default:
		return fmt.Sprintf("global pending approval queue is full (%d/%d); wait for existing approvals to be resolved",
			e.Current, e.Limit)
	}
}

func (e *PendingLimitError) Unwrap() error { return ErrPendingLimit }

func pendingSettingInt(ctx context.Context, tx *sql.Tx, key string, fallback int) (int, error) {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return fallback, nil
	}
	return n, nil
}

func pendingLimitsTx(ctx context.Context, tx *sql.Tx) (pendingLimits, error) {
	perScope, err := pendingSettingInt(ctx, tx, "intercept_pending_max_per_scope", defaultPendingMaxPerScope)
	if err != nil {
		return pendingLimits{}, err
	}
	global, err := pendingSettingInt(ctx, tx, "intercept_pending_max_global", defaultPendingMaxGlobal)
	if err != nil {
		return pendingLimits{}, err
	}
	perMinute, err := pendingSettingInt(ctx, tx, "intercept_pending_rate_per_minute", defaultPendingRatePerMinute)
	if err != nil {
		return pendingLimits{}, err
	}
	return pendingLimits{perScope: perScope, global: global, perMinute: perMinute}, nil
}

// lockPendingAdmission serializes queue/rate admission checks in a fixed lock
// order. Every production pending INSERT path calls this in the same
// transaction as the INSERT, so concurrent instances cannot oversubscribe.
func lockPendingAdmission(ctx context.Context, tx *sql.Tx, scope pendingScope, limits pendingLimits) error {
	if limits.global > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`,
			pendingAdmissionLockClass, pendingAdmissionGlobalLockID); err != nil {
			return err
		}
	}
	// Always serialize per scope, even when limits are disabled, so callers
	// such as FindOrCreateTargetRequest keep their uniqueness guarantee.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`,
		pendingAdmissionLockClass, scope.label()); err != nil {
		return err
	}
	return nil
}

func countPendingScope(ctx context.Context, tx *sql.Tx, scope pendingScope, where string) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM intercept_pending
WHERE `+where+`
  AND (
    ($1 <> '' AND task_id=$1) OR
    ($1 = '' AND $2 <> 0 AND conversation_id=$2) OR
    ($1 = '' AND $2 = 0 AND task_id IS NULL AND conversation_id IS NULL AND agent_name=$3)
  )`, scope.taskID, scope.convID, scope.agentName).Scan(&count)
	return count, err
}

func checkPendingAdmissionCounts(ctx context.Context, tx *sql.Tx, scope pendingScope, limits pendingLimits) error {
	if limits.perMinute > 0 {
		count, err := countPendingScope(ctx, tx, scope, `created_at >= NOW() - INTERVAL '1 minute'`)
		if err != nil {
			return err
		}
		if count >= limits.perMinute {
			return &PendingLimitError{
				Kind: "rate", Scope: scope.label(), Current: count, Limit: limits.perMinute, RetryAfterSec: 60,
			}
		}
	}
	if limits.perScope > 0 {
		count, err := countPendingScope(ctx, tx, scope,
			`status='pending' AND (expires_at IS NULL OR expires_at > NOW())`)
		if err != nil {
			return err
		}
		if count >= limits.perScope {
			return &PendingLimitError{
				Kind: "scope_queue", Scope: scope.label(), Current: count, Limit: limits.perScope,
			}
		}
	}
	if limits.global > 0 {
		var count int
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM intercept_pending
WHERE status='pending' AND (expires_at IS NULL OR expires_at > NOW())`).Scan(&count); err != nil {
			return err
		}
		if count >= limits.global {
			return &PendingLimitError{Kind: "global_queue", Scope: "global", Current: count, Limit: limits.global}
		}
	}
	return nil
}

func admitPendingInsert(ctx context.Context, tx *sql.Tx, scope pendingScope) error {
	limits, err := pendingLimitsTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := lockPendingAdmission(ctx, tx, scope, limits); err != nil {
		return err
	}
	return checkPendingAdmissionCounts(ctx, tx, scope, limits)
}
