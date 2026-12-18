package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

type snapshotRow struct {
	ID            int64
	OwnerScopeID  int64
	Plane         string
	SourceKind    string
	SourceID      string
	SnapshotKey   string
	StartedAt     time.Time
	ChunkCount    int
	StaleKinds    []string
	ManifestHash  string
	Status        string
	AcceptedCount int
	Summary       []byte
	CreatedAt     time.Time
}

func normalizedStaleKinds(kinds []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		kind = strings.ToLower(strings.TrimSpace(kind))
		if kind == "" || seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}

func equalStringSets(a, b []string) bool {
	na := normalizedStaleKinds(a)
	nb := normalizedStaleKinds(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

func snapshotManifestHash(ownerScopeID int64, plane, sourceKind, sourceID, snapshotKey string,
	startedAt time.Time, chunkCount int, staleKinds []string) (string, error) {
	manifest := map[string]any{
		"owner_scope_id": ownerScopeID, "plane": plane,
		"source_kind": sourceKind, "source_id": sourceID,
		"snapshot_key": snapshotKey,
		"started_at":   startedAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano),
		"chunk_count":  chunkCount,
		"stale_kinds":  normalizedStaleKinds(staleKinds),
	}
	return assetplane.HashJSON(manifest)
}

// lockIngestSnapshotSourceTx serializes snapshot lifecycle transitions for one
// (owner scope, plane, source) tuple. It must be acquired before any snapshot
// row lock so concurrent finalize/abort/ingest calls cannot deadlock or settle
// stale state out of started_at order.
func lockIngestSnapshotSourceTx(tx *sql.Tx, ownerScopeID int64, plane, sourceKind, sourceID string) error {
	if tx == nil || ownerScopeID <= 0 {
		return nil
	}
	key := fmt.Sprintf("suncrow:asset_ingest_snapshot:%d:%s:%s:%s", ownerScopeID, plane, sourceKind, sourceID)
	_, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key)
	return err
}

func snapshotSourceTupleTx(tx *sql.Tx, snapshotID int64) (int64, string, string, string, error) {
	var ownerScopeID int64
	var plane, sourceKind, sourceID string
	err := tx.QueryRow(`
SELECT owner_scope_id, plane, source_kind, source_id
FROM asset_ingest_snapshots
WHERE id = $1`, snapshotID).Scan(&ownerScopeID, &plane, &sourceKind, &sourceID)
	return ownerScopeID, plane, sourceKind, sourceID, err
}

func loadSnapshotForUpdateTx(tx *sql.Tx, snapshotID int64) (*snapshotRow, error) {
	var row snapshotRow
	var staleRaw []byte
	err := tx.QueryRow(`
SELECT id, owner_scope_id, plane, source_kind, source_id, snapshot_key, started_at,
       chunk_count, array_to_json(stale_kinds)::text, manifest_hash, status,
       accepted_chunks, summary, created_at
FROM asset_ingest_snapshots
WHERE id = $1
FOR UPDATE`, snapshotID).Scan(
		&row.ID, &row.OwnerScopeID, &row.Plane, &row.SourceKind, &row.SourceID,
		&row.SnapshotKey, &row.StartedAt, &row.ChunkCount, &staleRaw, &row.ManifestHash,
		&row.Status, &row.AcceptedCount, &row.Summary, &row.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(staleRaw, &row.StaleKinds)
	return &row, nil
}

// FinalizeSnapshot settles a complete snapshot exactly once. It only marks
// declared kinds stale when every declared chunk completed without rejected
// items and no newer snapshot has already superseded this one.
func (svc *AssetIngestService) FinalizeSnapshot(ctx context.Context, ownerScopeID, snapshotID int64, plane string) (map[string]any, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if snapshotID <= 0 {
		return nil, assetplane.IngestErrorf("invalid_snapshot", "snapshot id is required")
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	tupleOwner, tuplePlane, tupleSourceKind, tupleSourceID, err := snapshotSourceTupleTx(tx, snapshotID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, assetplane.IngestErrorf("snapshot_not_found", "snapshot was not found")
	}
	if err != nil {
		return nil, err
	}
	if err := lockIngestSnapshotSourceTx(tx, tupleOwner, tuplePlane, tupleSourceKind, tupleSourceID); err != nil {
		return nil, err
	}
	snap, err := loadSnapshotForUpdateTx(tx, snapshotID)
	if err != nil {
		return nil, err
	}
	if snap == nil || snap.OwnerScopeID != ownerScopeID || (plane != "" && snap.Plane != plane) {
		return nil, assetplane.IngestErrorf("snapshot_not_found", "snapshot was not found")
	}
	if snap.OwnerScopeID != tupleOwner || snap.Plane != tuplePlane ||
		snap.SourceKind != tupleSourceKind || snap.SourceID != tupleSourceID {
		return nil, assetplane.IngestErrorf("snapshot_conflict", "snapshot source changed concurrently; retry")
	}
	if snap.Status == "completed" {
		var out map[string]any
		_ = json.Unmarshal(snap.Summary, &out)
		if out == nil {
			out = map[string]any{}
		}
		out["snapshot_id"] = snap.ID
		out["status"] = "completed"
		out["replayed"] = true
		return out, nil
	}
	if snap.Status != "open" {
		return nil, assetplane.IngestErrorf("snapshot_not_open", "snapshot is %s", snap.Status)
	}
	if svc.nowUTC().Sub(snap.CreatedAt) > assetplane.SnapshotTTL {
		summaryRaw, _ := json.Marshal(map[string]any{
			"snapshot_id": snap.ID, "status": "expired", "stale": 0,
		})
		if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='expired', summary=$2::jsonb, completed_at=now()
WHERE id=$1 AND status='open'`, snap.ID, string(summaryRaw)); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, assetplane.IngestErrorf("snapshot_expired", "snapshot exceeded its TTL; start a new snapshot")
	}
	if snap.ChunkCount <= 0 {
		return nil, assetplane.IngestErrorf("snapshot_incomplete", "snapshot has no declared chunks")
	}

	rows, err := tx.QueryContext(ctx, `
SELECT chunk_index, status, snapshot_final
FROM asset_ingest_batches
WHERE snapshot_id = $1
ORDER BY chunk_index`, snapshotID)
	if err != nil {
		return nil, err
	}
	seenChunks := map[int]bool{}
	lastFinal := false
	for rows.Next() {
		var index int
		var status string
		var final bool
		if err := rows.Scan(&index, &status, &final); err != nil {
			rows.Close()
			return nil, err
		}
		if index < 0 || index >= snap.ChunkCount {
			rows.Close()
			return nil, assetplane.IngestErrorf("snapshot_incomplete", "snapshot contains an out-of-range chunk")
		}
		if status != "completed" {
			rows.Close()
			return nil, assetplane.IngestErrorf("snapshot_incomplete", "snapshot chunk %d is not completed", index)
		}
		seenChunks[index] = true
		if index == snap.ChunkCount-1 {
			lastFinal = final
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(seenChunks) != snap.ChunkCount {
		return nil, assetplane.IngestErrorf("snapshot_incomplete", "snapshot has %d of %d chunks", len(seenChunks), snap.ChunkCount)
	}
	if !lastFinal {
		return nil, assetplane.IngestErrorf("snapshot_incomplete", "last snapshot chunk was not declared final")
	}

	var rejected int
	if err := tx.QueryRowContext(ctx, `
SELECT count(*)
FROM asset_ingest_items i
JOIN asset_ingest_batches b ON b.id = i.batch_id
WHERE b.snapshot_id = $1 AND i.outcome = 'rejected'`, snapshotID).Scan(&rejected); err != nil {
		return nil, err
	}
	if rejected > 0 {
		return nil, assetplane.IngestErrorf("snapshot_incomplete", "snapshot contains rejected items")
	}

	var newerCompleted bool
	if err := tx.QueryRowContext(ctx, `
SELECT EXISTS(
    SELECT 1 FROM asset_ingest_snapshots
    WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4
      AND id <> $5 AND status = 'completed'
      AND (started_at > $6 OR (started_at = $6 AND id > $5))
)`, snap.OwnerScopeID, snap.Plane, snap.SourceKind, snap.SourceID, snap.ID, snap.StartedAt).Scan(&newerCompleted); err != nil {
		return nil, err
	}
	summary := map[string]any{
		"snapshot_id": snap.ID,
		"plane":       snap.Plane,
		"started_at":  snap.StartedAt.UTC().Format(time.RFC3339Nano),
		"chunk_count": snap.ChunkCount,
		"stale_kinds": snap.StaleKinds,
		"stale":       0,
	}
	if newerCompleted {
		summary["status"] = "superseded"
		summary["superseded"] = true
		summaryRaw, _ := json.Marshal(summary)
		if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='superseded', summary=$2::jsonb, completed_at=now()
WHERE id=$1`, snap.ID, string(summaryRaw)); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return summary, nil
	}

	p := &planeIngestTx{
		tx: tx, scopeID: snap.OwnerScopeID, plane: snap.Plane,
		sourceKind: snap.SourceKind, sourceID: snap.SourceID,
		seenAt: snap.StartedAt, result: newEmptyApplyResult(),
		evidenceSet: map[int64]bool{},
	}
	stale := 0
	if len(snap.StaleKinds) > 0 {
		stale, err = p.markUnseenStaleKinds(snap.Plane, snap.StaleKinds, snap.StartedAt)
		if err != nil {
			return nil, err
		}
	}
	summary["stale"] = stale
	summary["status"] = "completed"
	summaryRaw, _ := json.Marshal(summary)
	if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='completed', accepted_chunks=$2, summary=$3::jsonb, completed_at=now()
WHERE id=$1`, snap.ID, snap.ChunkCount, string(summaryRaw)); err != nil {
		return nil, err
	}
	// Older still-open snapshots from the same source are now superseded.
	if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='superseded', completed_at=now()
WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4
  AND id <> $5 AND status='open'
  AND (started_at < $6 OR (started_at = $6 AND id < $5))`,
		snap.OwnerScopeID, snap.Plane, snap.SourceKind, snap.SourceID, snap.ID, snap.StartedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return summary, nil
}

// AbortSnapshot closes an incomplete snapshot without settling stale.
func (svc *AssetIngestService) AbortSnapshot(ctx context.Context, ownerScopeID, snapshotID int64, plane string) (map[string]any, error) {
	if snapshotID <= 0 {
		return nil, assetplane.IngestErrorf("invalid_snapshot", "snapshot id is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	tupleOwner, tuplePlane, tupleSourceKind, tupleSourceID, err := snapshotSourceTupleTx(tx, snapshotID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, assetplane.IngestErrorf("snapshot_not_found", "snapshot was not found")
	}
	if err != nil {
		return nil, err
	}
	if err := lockIngestSnapshotSourceTx(tx, tupleOwner, tuplePlane, tupleSourceKind, tupleSourceID); err != nil {
		return nil, err
	}
	snap, err := loadSnapshotForUpdateTx(tx, snapshotID)
	if err != nil {
		return nil, err
	}
	if snap == nil || snap.OwnerScopeID != ownerScopeID || (plane != "" && snap.Plane != plane) {
		return nil, assetplane.IngestErrorf("snapshot_not_found", "snapshot was not found")
	}
	if snap.OwnerScopeID != tupleOwner || snap.Plane != tuplePlane ||
		snap.SourceKind != tupleSourceKind || snap.SourceID != tupleSourceID {
		return nil, assetplane.IngestErrorf("snapshot_conflict", "snapshot source changed concurrently; retry")
	}
	switch snap.Status {
	case "aborted":
		return map[string]any{"snapshot_id": snap.ID, "status": "aborted", "replayed": true}, nil
	case "completed":
		return nil, assetplane.IngestErrorf("snapshot_closed", "completed snapshot cannot be aborted")
	case "open":
	default:
		return nil, assetplane.IngestErrorf("snapshot_not_open", "snapshot is %s", snap.Status)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='aborted', completed_at=now()
WHERE id=$1`, snap.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"snapshot_id": snap.ID, "status": "aborted", "stale": 0}, nil
}

func (svc *AssetIngestService) maybeAutoFinalizeSnapshot(ctx context.Context, inCtx assetplane.IngestContext, plane string, snapshotID, ownerScopeID int64, snap *assetplane.SnapshotRef) error {
	if snap == nil || snapshotID <= 0 {
		return nil
	}
	// Chunks can arrive out of order. Whenever a chunk commits, check whether
	// the whole manifest is present and the declared last chunk carried
	// final=true; then settle exactly once.
	var completed int
	var lastFinal bool
	if err := svc.db.QueryRowContext(ctx, `
SELECT count(*),
       COALESCE(bool_or(CASE WHEN chunk_index=$2 THEN snapshot_final ELSE FALSE END), FALSE)
FROM asset_ingest_batches
WHERE snapshot_id=$1 AND status='completed'`, snapshotID, snap.ChunkCount-1).Scan(&completed, &lastFinal); err != nil {
		return err
	}
	if completed != snap.ChunkCount || !lastFinal {
		return nil
	}
	_, err := svc.FinalizeSnapshot(ctx, ownerScopeID, snapshotID, plane)
	if err != nil {
		if assetplane.IsIngestError(err, "snapshot_incomplete") || assetplane.IsIngestError(err, "snapshot_not_open") {
			return nil
		}
		return err
	}
	return nil
}

// ExpireOpenSnapshots closes open snapshots past their TTL without settling
// stale. It is safe to run periodically or manually.
func (svc *AssetIngestService) ExpireOpenSnapshots(ctx context.Context, olderThan time.Time) (int64, error) {
	if svc == nil || svc.db == nil {
		return 0, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if olderThan.IsZero() {
		olderThan = svc.nowUTC().Add(-assetplane.SnapshotTTL)
	}
	res, err := svc.db.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='expired', completed_at=now()
WHERE status='open' AND created_at < $1`, olderThan)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

// IngestSnapshotStats summarizes snapshot health for diagnostics and alerting.
type IngestSnapshotStats struct {
	Open             int64 `json:"open"`
	Expired          int64 `json:"expired"`
	Superseded       int64 `json:"superseded"`
	Failed           int64 `json:"failed"`
	OldestOpenSecs   int64 `json:"oldest_open_seconds"`
	CompletedBatches int64 `json:"completed_batches"`
	FailedBatches    int64 `json:"failed_batches"`
	Candidates       int64 `json:"pending_candidates"`
}

// IngestStats returns operational counters without exposing evidence.
func (svc *AssetIngestService) IngestStats(ctx context.Context) (*IngestSnapshotStats, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var out IngestSnapshotStats
	if err := svc.db.QueryRowContext(ctx, `
SELECT
  count(*) FILTER (WHERE status='open'),
  count(*) FILTER (WHERE status='expired'),
  count(*) FILTER (WHERE status='superseded'),
  count(*) FILTER (WHERE status IN ('aborted')),
  COALESCE(MAX(EXTRACT(EPOCH FROM (now()-created_at))::bigint) FILTER (WHERE status='open'), 0)
FROM asset_ingest_snapshots`).Scan(
		&out.Open, &out.Expired, &out.Superseded, &out.Failed, &out.OldestOpenSecs,
	); err != nil {
		return nil, err
	}
	if err := svc.db.QueryRowContext(ctx, `
SELECT
  count(*) FILTER (WHERE status='completed'),
  count(*) FILTER (WHERE status='failed')
FROM asset_ingest_batches`).Scan(&out.CompletedBatches, &out.FailedBatches); err != nil {
		return nil, err
	}
	if err := svc.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_candidates WHERE state='pending'`).Scan(&out.Candidates); err != nil {
		return nil, err
	}
	return &out, nil
}
