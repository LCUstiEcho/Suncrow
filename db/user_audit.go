package db

import (
	"encoding/json"
	"time"
)

// UserAuditEvent is one authentication or user-lifecycle row from
// audit_events.
type UserAuditEvent struct {
	ID          int64           `json:"id"`
	OccurredAt  time.Time       `json:"occurred_at"`
	ActorUserID *int64          `json:"actor_user_id,omitempty"`
	ActorID     string          `json:"actor_id"`
	Action      string          `json:"action"`
	Target      string          `json:"target"`
	Before      json.RawMessage `json:"before,omitempty"`
	After       json.RawMessage `json:"after,omitempty"`
	RemoteAddr  string          `json:"remote_addr,omitempty"`
}

// RecordUserAudit appends one authentication/user lifecycle event. A nil
// before or after is stored as SQL NULL. It never replaces an error from the
// caller's main operation.
func (d *DB) RecordUserAudit(actorUserID *int64, actorID, action, target string, before, after any, remoteAddr string) error {
	if actorID == "" {
		actorID = "system"
	}
	toJSON := func(v any) (any, error) {
		if v == nil {
			return nil, nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	b, err := toJSON(before)
	if err != nil {
		return err
	}
	a, err := toJSON(after)
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO audit_events
(actor_type, actor_id, actor_user_id, action, target, before, after, remote_addr)
VALUES ('user', $1, $2, $3, $4, $5::jsonb, $6::jsonb, $7)`,
		actorID, actorUserID, action, target, b, a, remoteAddr)
	return err
}

// UserAuditFilter selects authentication/user lifecycle audit rows.
type UserAuditFilter struct {
	Action string
	Actor  string
	Target string
	Before time.Time
	Limit  int
}

// ListUserAudit returns auth.* and user.* audit events, newest first.
func (d *DB) ListUserAudit(f UserAuditFilter) ([]UserAuditEvent, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	var before any
	if !f.Before.IsZero() {
		before = f.Before
	}
	rows, err := d.Query(`SELECT id, occurred_at, actor_user_id, actor_id, action, target, before, after, remote_addr
FROM audit_events
WHERE (action LIKE 'user.%' OR action LIKE 'auth.%')
  AND ($1 = '' OR action = $1)
  AND ($2 = '' OR actor_id = $2)
  AND ($3 = '' OR target = $3)
  AND ($4::timestamptz IS NULL OR occurred_at < $4)
ORDER BY occurred_at DESC, id DESC
LIMIT $5`, f.Action, f.Actor, f.Target, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserAuditEvent
	for rows.Next() {
		var e UserAuditEvent
		if err := rows.Scan(&e.ID, &e.OccurredAt, &e.ActorUserID, &e.ActorID, &e.Action,
			&e.Target, &e.Before, &e.After, &e.RemoteAddr); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
