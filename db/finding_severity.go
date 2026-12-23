package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrFindingSeverityInvalid is returned when a severity is not one of
// critical/high/medium/low (after trim + lower normalization).
var ErrFindingSeverityInvalid = errors.New("severity must be critical, high, medium or low")

// FindingSeverityChange is one CAS-guarded severity edit. ExpectedSeverity is
// optional (empty = unconditional); when set, a mismatch is reported as
// Conflict instead of overwriting a concurrent decision. Reason is stored in
// the audit row's after JSON.
type FindingSeverityChange struct {
	FindingID        int64
	Severity         string
	ExpectedSeverity string
	ActorType        string
	ActorID          string
	ActorUserID      *int64
	Reason           string
	SkipAudit        bool
}

// FindingSeverityResult describes the outcome of ChangeFindingSeverity.
type FindingSeverityResult struct {
	FindingID int64
	Found     bool
	Changed   bool
	Conflict  bool
	Previous  string
	Current   string
	NodeID    *int64
	TaskID    *int64
}

// NormalizeFindingSeverity trims and lowercases a severity so callers that
// accept model input ("High") share one canonical form.
func NormalizeFindingSeverity(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ChangeFindingSeverity updates a standalone finding's severity in one
// transaction: lock the row, optionally verify the expected value, update the
// row, mirror the value onto the originating exploration node payload, and
// append an audit_events row. A repeated call with the same target value is an
// idempotent no-op (no audit row).
func (d *DB) ChangeFindingSeverity(ctx context.Context, ch FindingSeverityChange) (*FindingSeverityResult, error) {
	next := NormalizeFindingSeverity(ch.Severity)
	if !ValidSeverity(next) {
		return nil, fmt.Errorf("%w: %q", ErrFindingSeverityInvalid, ch.Severity)
	}
	expected := NormalizeFindingSeverity(ch.ExpectedSeverity)
	if expected != "" && !ValidSeverity(expected) {
		return nil, fmt.Errorf("%w: expected %q", ErrFindingSeverityInvalid, ch.ExpectedSeverity)
	}
	res := &FindingSeverityResult{FindingID: ch.FindingID}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var from string
	var taskID, nodeID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT severity, task_id, node_id FROM findings WHERE id=$1 FOR UPDATE`, ch.FindingID).
		Scan(&from, &taskID, &nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	res.Found = true
	res.Previous = from
	res.Current = from
	if taskID.Valid {
		v := taskID.Int64
		res.TaskID = &v
	}
	if nodeID.Valid {
		v := nodeID.Int64
		res.NodeID = &v
	}
	if expected != "" && from != expected {
		res.Conflict = true
		return res, tx.Commit()
	}
	if from == next {
		return res, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE findings SET severity=$2 WHERE id=$1`, ch.FindingID, next); err != nil {
		return nil, err
	}
	if nodeID.Valid {
		tag, err := tx.ExecContext(ctx, `UPDATE exploration_nodes
			SET payload = jsonb_set(payload, '{severity}', to_jsonb($2::text))
			WHERE id=$1 AND kind='finding'`, nodeID.Int64, next)
		if err != nil {
			return nil, err
		}
		if n, _ := tag.RowsAffected(); n != 1 {
			return nil, fmt.Errorf("finding %d origin node %d is missing", ch.FindingID, nodeID.Int64)
		}
	}
	if !ch.SkipAudit {
		if err := recordFindingSeverityAuditTx(ctx, tx, ch, res.TaskID, from, next); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	res.Changed = true
	res.Current = next
	return res, nil
}

func recordFindingSeverityAuditTx(ctx context.Context, tx *sql.Tx, ch FindingSeverityChange, taskID *int64, from, next string) error {
	actorType := strings.TrimSpace(ch.ActorType)
	switch actorType {
	case "user", "agent", "system":
	default:
		actorType = "system"
	}
	actorID := strings.TrimSpace(ch.ActorID)
	if actorID == "" {
		actorID = "system"
	}
	var taskArg any
	if taskID != nil && *taskID > 0 {
		taskArg = *taskID
	}
	before, _ := json.Marshal(map[string]any{"severity": from})
	after, _ := json.Marshal(map[string]any{"severity": next, "reason": strings.TrimSpace(ch.Reason)})
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_events
(actor_type, actor_id, actor_user_id, task_id, action, target, before, after)
VALUES ($1, $2, $3, $4, 'finding.severity.changed', $5, $6::jsonb, $7::jsonb)`,
		actorType, actorID, ch.ActorUserID, taskArg, fmt.Sprintf("finding:%d", ch.FindingID), string(before), string(after))
	return err
}
