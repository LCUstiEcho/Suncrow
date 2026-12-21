package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// GuardrailChange attributes an operator-visible change to a non-rule
// guardrail setting. Rule changes use intercept_rule_versions instead.
type GuardrailChange struct {
	Category  string
	ObjectKey string
	Action    string
	Actor     string
	Source    string
	Reason    string
}

// GuardrailConfigChange replaces one or more guardrail settings atomically,
// advances the shared policy revision and appends an audit record containing
// the before/after values. Unchanged values are omitted.
func (d *DB) GuardrailConfigChange(ctx context.Context, change GuardrailChange, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before := make(map[string]string, len(values))
	after := make(map[string]string, len(values))
	for key, value := range values {
		var current string
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&current)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil && current == value {
			continue
		}
		if err == nil {
			before[key] = current
		}
		after[key] = value
	}
	if len(after) == 0 {
		return tx.Commit()
	}
	for key, value := range after {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, key, value); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE intercept_policy_state SET revision=revision+1, updated_at=NOW() WHERE id=1`); err != nil {
		return err
	}
	beforeJSON, _ := json.Marshal(before)
	afterJSON, _ := json.Marshal(after)
	actor := strings.TrimSpace(change.Actor)
	if actor == "" {
		actor = "system"
	}
	action := strings.TrimSpace(change.Action)
	if action == "" {
		action = "update"
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO guardrail_change_log(category, object_key, action, actor, source, reason, before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		change.Category, change.ObjectKey, action, actor, change.Source,
		strings.TrimSpace(change.Reason), string(beforeJSON), string(afterJSON)); err != nil {
		return err
	}
	return tx.Commit()
}

// GuardrailChangeLogRow is one non-rule guardrail configuration audit entry.
type GuardrailChangeLogRow struct {
	ID        int64          `json:"id"`
	CreatedAt string         `json:"created_at"`
	Category  string         `json:"category"`
	ObjectKey string         `json:"object_key"`
	Action    string         `json:"action"`
	Actor     string         `json:"actor"`
	Source    string         `json:"source"`
	Reason    string         `json:"reason"`
	Before    map[string]any `json:"before,omitempty"`
	After     map[string]any `json:"after,omitempty"`
}

// ListGuardrailChanges returns the newest non-rule guardrail changes.
func (d *DB) ListGuardrailChanges(limit int) ([]GuardrailChangeLogRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Query(`
SELECT id, created_at, category, object_key, action, actor, source, reason, before, after
FROM guardrail_change_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GuardrailChangeLogRow, 0, limit)
	for rows.Next() {
		var row GuardrailChangeLogRow
		var created time.Time
		var before, after []byte
		if err := rows.Scan(&row.ID, &created, &row.Category, &row.ObjectKey, &row.Action,
			&row.Actor, &row.Source, &row.Reason, &before, &after); err != nil {
			return nil, err
		}
		row.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		if len(before) > 0 {
			_ = json.Unmarshal(before, &row.Before)
		}
		if len(after) > 0 {
			_ = json.Unmarshal(after, &row.After)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// GuardrailLimitEvent is a pending queue/rate rejection summary without tool
// input or credentials.
type GuardrailLimitEvent struct {
	ID        int64  `json:"id"`
	CreatedAt string `json:"created_at"`
	Kind      string `json:"kind"`
	Scope     string `json:"scope"`
	Current   int    `json:"current"`
	Maximum   int    `json:"maximum"`
}

// GuardrailPauseImpact summarizes approvals and queue protections observed
// while automatic approvals were paused.
type GuardrailPauseImpact struct {
	Created     int `json:"created"`
	Allowed     int `json:"allowed"`
	Denied      int `json:"denied"`
	Timeout     int `json:"timeout"`
	Pending     int `json:"pending"`
	LimitEvents int `json:"limit_events"`
}

// GuardrailImpactSince counts approval rows and queue-limit events created at
// or after since. It is used when an operator resumes automatic approvals.
func (d *DB) GuardrailImpactSince(since time.Time) (GuardrailPauseImpact, error) {
	var out GuardrailPauseImpact
	err := d.QueryRow(`
SELECT
  COUNT(*),
  COUNT(*) FILTER (WHERE status='allowed'),
  COUNT(*) FILTER (WHERE status='denied'),
  COUNT(*) FILTER (WHERE status='timeout'),
  COUNT(*) FILTER (WHERE status='pending')
FROM intercept_pending WHERE created_at >= $1`, since).Scan(
		&out.Created, &out.Allowed, &out.Denied, &out.Timeout, &out.Pending)
	if err != nil {
		return out, err
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM guardrail_limit_events WHERE created_at >= $1`, since).Scan(&out.LimitEvents); err != nil {
		return out, err
	}
	return out, nil
}

// RecordGuardrailLimitEvent records that a pending request was refused by a
// guardrail limit. Callers throttle repeated events per scope.
func (d *DB) RecordGuardrailLimitEvent(ctx context.Context, kind, scope string, current, maximum int) error {
	_, err := d.ExecContext(ctx, `
INSERT INTO guardrail_limit_events(limit_kind, scope, current, maximum) VALUES ($1, $2, $3, $4)`,
		kind, scope, current, maximum)
	return err
}

// ListGuardrailLimitEvents returns recent pending-limit rejections.
func (d *DB) ListGuardrailLimitEvents(limit int) ([]GuardrailLimitEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Query(`
SELECT id, created_at, limit_kind, scope, current, maximum
FROM guardrail_limit_events ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GuardrailLimitEvent, 0, limit)
	for rows.Next() {
		var row GuardrailLimitEvent
		var created time.Time
		if err := rows.Scan(&row.ID, &created, &row.Kind, &row.Scope, &row.Current, &row.Maximum); err != nil {
			return nil, err
		}
		row.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		out = append(out, row)
	}
	return out, rows.Err()
}
