package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
)

// ControlOutboxEntry is one persisted panel -> agent control message. Payload
// is the exact JSON envelope, including v/seq/id, so replay does not rebuild it.
type ControlOutboxEntry struct {
	Seq       uint64
	Kind      string
	Payload   []byte
	CreatedAt time.Time
	ExpiresAt time.Time
}

// EnqueueControl allocates the next runner control seq and stores the encoded
// message in the outbox in one transaction. build must set seq/id/sent_at on
// the envelope before returning it.
func (s *ProxyNodeStore) EnqueueControl(
	ctx context.Context, runnerID, kind string,
	build func(seq uint64, id string, sentAt time.Time) (any, error),
) (ControlOutboxEntry, error) {
	if build == nil {
		return ControlOutboxEntry{}, errors.New("control outbox: build function is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ControlOutboxEntry{}, err
	}
	defer tx.Rollback()
	var current int64
	err = tx.QueryRowContext(ctx, `
SELECT control_seq FROM runners WHERE id=$1 FOR UPDATE`, runnerID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return ControlOutboxEntry{}, fmt.Errorf("runner %s not found", runnerID)
	}
	if err != nil {
		return ControlOutboxEntry{}, err
	}
	if current < 0 || current == math.MaxInt64 {
		return ControlOutboxEntry{}, errors.New("control outbox: sequence exhausted")
	}
	seq := uint64(current + 1)
	id := uuid.NewString()
	sentAt := time.Now().UTC()
	msg, err := build(seq, id, sentAt)
	if err != nil {
		return ControlOutboxEntry{}, err
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return ControlOutboxEntry{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE runners SET control_seq=$2 WHERE id=$1`, runnerID, int64(seq)); err != nil {
		return ControlOutboxEntry{}, err
	}
	entry := ControlOutboxEntry{Seq: seq, Kind: kind, Payload: payload}
	err = tx.QueryRowContext(ctx, `
INSERT INTO runner_control_outbox (runner_id, seq, kind, payload)
VALUES ($1, $2, $3, $4::jsonb)
RETURNING created_at, expires_at`,
		runnerID, int64(seq), kind, string(payload)).Scan(&entry.CreatedAt, &entry.ExpiresAt)
	if err != nil {
		return ControlOutboxEntry{}, err
	}
	if err := tx.Commit(); err != nil {
		return ControlOutboxEntry{}, err
	}
	return entry, nil
}

// PendingControls returns unacked, unexpired messages after afterSeq in seq
// order. Replay is at-least-once; the agent deduplicates by seq.
func (s *ProxyNodeStore) PendingControls(
	ctx context.Context, runnerID string, afterSeq uint64, limit int,
) ([]ControlOutboxEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if afterSeq > math.MaxInt64 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT seq, kind, payload, created_at, expires_at
FROM runner_control_outbox
WHERE runner_id=$1 AND acked_at IS NULL AND seq>$2 AND expires_at > now()
ORDER BY seq
LIMIT $3`, runnerID, int64(afterSeq), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ControlOutboxEntry
	for rows.Next() {
		var (
			item ControlOutboxEntry
			seq  int64
		)
		if err := rows.Scan(
			&seq, &item.Kind, &item.Payload, &item.CreatedAt, &item.ExpiresAt,
		); err != nil {
			return nil, err
		}
		if seq <= 0 {
			return nil, errors.New("control outbox: stored sequence is invalid")
		}
		item.Seq = uint64(seq)
		out = append(out, item)
	}
	return out, rows.Err()
}

// AckControl marks one seq applied (or definitively rejected) by the agent.
func (s *ProxyNodeStore) AckControl(ctx context.Context, runnerID string, seq uint64) error {
	if seq == 0 || seq > math.MaxInt64 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE runner_control_outbox
SET acked_at=now()
WHERE runner_id=$1 AND seq=$2 AND acked_at IS NULL`, runnerID, int64(seq))
	return err
}

// AckControlThrough advances the durable acknowledgement watermark reported by
// an agent in Hello. It clears rows whose individual acks were lost.
func (s *ProxyNodeStore) AckControlThrough(ctx context.Context, runnerID string, seq uint64) error {
	if seq == 0 || seq > math.MaxInt64 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE runner_control_outbox
SET acked_at=now()
WHERE runner_id=$1 AND seq<=$2 AND acked_at IS NULL`, runnerID, int64(seq))
	return err
}

// HasExpiredUnacked reports whether the outbox lost a message the agent may
// still need. Until state_snapshot is implemented the caller must fail closed
// rather than continue with an incomplete incremental state.
func (s *ProxyNodeStore) HasExpiredUnacked(
	ctx context.Context, runnerID string, afterSeq uint64,
) (bool, error) {
	if afterSeq > math.MaxInt64 {
		afterSeq = math.MaxInt64
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM runner_control_outbox
    WHERE runner_id=$1 AND acked_at IS NULL AND seq>$2 AND expires_at <= now()
)`, runnerID, int64(afterSeq)).Scan(&exists)
	return exists, err
}

// AdvanceControlSeq heals the panel-side sequence after a restore from an
// older backup while an agent kept a newer durable watermark. It only moves the
// counter forward and returns the resulting value.
func (s *ProxyNodeStore) AdvanceControlSeq(
	ctx context.Context, runnerID string, atLeast uint64,
) (uint64, error) {
	if atLeast > math.MaxInt64 {
		return 0, errors.New("control outbox: sequence is out of range")
	}
	var current int64
	err := s.db.QueryRowContext(ctx, `
UPDATE runners
SET control_seq = GREATEST(control_seq, $2)
WHERE id=$1
RETURNING control_seq`, runnerID, int64(atLeast)).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("runner %s not found", runnerID)
	}
	if err != nil {
		return 0, err
	}
	if current < 0 {
		return 0, errors.New("control outbox: stored sequence is invalid")
	}
	return uint64(current), nil
}
