package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

// finalizeConnectorTx runs inside the connector writer transaction. It records
// the authoritative identifiers and field claims for every object the writer
// created, updated or observed, and persists snapshot manifest metadata when
// the caller attached a complete snapshot. Keeping this inside the same
// transaction guarantees a failed sync never leaves completed snapshot
// metadata behind.
func (p *planeIngestTx) finalizeConnectorTx() error {
	if p == nil || p.tx == nil || p.plane == AssetPlaneExternal {
		return nil
	}
	if err := p.syncConnectorMetadataTx(); err != nil {
		return err
	}
	if p.snapshotKey != "" {
		return p.recordConnectorSnapshotTx()
	}
	return nil
}

func (p *planeIngestTx) syncConnectorMetadataTx() error {
	if len(p.touchedRefs) == 0 {
		return nil
	}
	refIDs := make([]int64, 0, len(p.touchedRefs))
	for refID := range p.touchedRefs {
		if refID > 0 {
			refIDs = append(refIDs, refID)
		}
	}
	sort.Slice(refIDs, func(i, j int) bool { return refIDs[i] < refIDs[j] })

	rows, err := p.tx.Query(`
SELECT id, kind FROM asset_refs
WHERE owner_scope_id=$1 AND id = ANY($2::bigint[])`,
		p.scopeID, marshalInt64Array(refIDs))
	if err != nil {
		return err
	}
	type refKind struct {
		id   int64
		kind string
	}
	refs := make([]refKind, 0, len(refIDs))
	for rows.Next() {
		var rk refKind
		if err := rows.Scan(&rk.id, &rk.kind); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, rk)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	priority := assetplane.SourcePriority(p.sourceKind)
	if priority <= 0 {
		priority = 80
	}
	confidence := 0.9
	if priority >= 90 {
		confidence = 0.95
	}
	for _, rk := range refs {
		if ingestPlaneTables[p.plane][rk.kind] == "" {
			continue
		}
		if err := p.recordObjectMetadataTx(rk.id, rk.kind, priority, confidence); err != nil {
			return err
		}
	}
	return nil
}

func (p *planeIngestTx) recordObjectMetadataTx(refID int64, kind string, priority int, confidence float64) error {
	table := ingestPlaneTables[p.plane][kind]
	if table == "" {
		return nil
	}
	row, err := loadObjectRowTx(p.tx, table, refID)
	if err != nil || row == nil {
		return err
	}
	observedAt := p.seenAt
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	bestStrength := ""
	for _, binding := range identityBindingsFromRow(p.plane, kind, row) {
		if err := upsertIdentifierBindingTx(p.tx, p.scopeID, refID, p.plane, kind, binding,
			p.sourceKind, p.sourceID, observedAt); err != nil {
			if assetplane.IsIngestError(err, "identity_conflict") {
				// Stable-identifier collisions with historical duplicates must be
				// reported by reconciliation, never by failing the connector sync.
				continue
			}
			return err
		}
		if identityStrengthRank(binding.Strength) > identityStrengthRank(bestStrength) {
			bestStrength = binding.Strength
		}
	}
	if bestStrength != "" {
		if _, err := p.tx.Exec(`
UPDATE asset_refs
SET identity_level=$2, updated_at=now()
WHERE id=$1
  AND CASE identity_level WHEN 'stable' THEN 3 WHEN 'corroborated' THEN 2 ELSE 1 END
    < CASE $2 WHEN 'stable' THEN 3 WHEN 'corroborated' THEN 2 ELSE 1 END`,
			refID, bestStrength); err != nil {
			return err
		}
	}

	fields := baselineClaimFields(kind, row)
	if len(fields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(fields))
	for field := range fields {
		keys = append(keys, field)
	}
	sort.Strings(keys)
	for _, field := range keys {
		value := normalizeClaimValue(fields[field])
		if isEmptyClaimValue(value) {
			continue
		}
		policy := assetplane.FieldPolicy(p.plane, kind, field)
		if policy == assetplane.PolicySetUnion && priority >= 90 {
			policy = assetplane.PolicySnapshotSet
		}
		if err := upsertFieldClaimTx(p.tx, p.scopeID, refID, field, p.sourceKind, p.sourceID,
			"connector_sync", priority, policy, confidence, value, observedAt); err != nil {
			return err
		}
	}
	return nil
}

func identityStrengthRank(strength string) int {
	switch strength {
	case assetplane.StrengthStable:
		return 3
	case assetplane.StrengthCorroborated:
		return 2
	case assetplane.StrengthLocator:
		return 1
	default:
		return 0
	}
}

func (p *planeIngestTx) recordConnectorSnapshotTx() error {
	startedAt := p.snapshotAt
	if startedAt.IsZero() {
		startedAt = p.seenAt
	}
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	chunks := p.snapshotChunks
	if chunks <= 0 {
		chunks = 1
	}
	staleKinds := normalizedStaleKinds(cleanStrings(p.snapshotTTL, 64, 128))
	manifestHash, err := snapshotManifestHash(p.scopeID, p.plane, p.sourceKind, p.sourceID,
		p.snapshotKey, startedAt, chunks, staleKinds)
	if err != nil {
		return assetplane.IngestErrorf("snapshot_conflict", "connector snapshot manifest could not be hashed")
	}

	summaryRaw, err := json.Marshal(map[string]any{
		"created": p.result.Created, "updated": p.result.Updated,
		"stale": p.result.Stale, "observations": p.result.Observations,
		"relations": p.result.Relations, "counts": p.result.Counts,
	})
	if err != nil {
		return err
	}
	var existingID int64
	var existingStatus, existingHash string
	var existingChunks int
	var existingStart time.Time
	err = p.tx.QueryRow(`
SELECT id, status, manifest_hash, chunk_count, started_at
FROM asset_ingest_snapshots
WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4 AND snapshot_key=$5
FOR UPDATE`,
		p.scopeID, p.plane, p.sourceKind, p.sourceID, p.snapshotKey).
		Scan(&existingID, &existingStatus, &existingHash, &existingChunks, &existingStart)
	sameStart := err == nil && existingStart.UTC().Truncate(time.Microsecond).Equal(startedAt.UTC().Truncate(time.Microsecond))
	var snapshotID int64
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := p.tx.QueryRow(`
INSERT INTO asset_ingest_snapshots(
    owner_scope_id, plane, source_kind, source_id, snapshot_key, started_at,
    chunk_count, stale_kinds, manifest_hash, status, accepted_chunks, summary,
    completed_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::text[],$9,'completed',$10,$11::jsonb,now())
RETURNING id`,
			p.scopeID, p.plane, p.sourceKind, p.sourceID, p.snapshotKey, startedAt,
			chunks, marshalStringArray(staleKinds), manifestHash, chunks, string(summaryRaw)).
			Scan(&snapshotID); err != nil {
			if isUniqueIngestErr(err) {
				return assetplane.IngestErrorf("snapshot_conflict", "connector snapshot was completed concurrently")
			}
			return err
		}
	case err != nil:
		return err
	case existingStatus == "completed":
		if existingHash != manifestHash || existingChunks != chunks || !sameStart {
			return assetplane.IngestErrorf("snapshot_conflict", "snapshot key was already completed with a different manifest")
		}
		return nil
	case existingStatus == "open":
		if existingHash != manifestHash || existingChunks != chunks || !sameStart {
			return assetplane.IngestErrorf("snapshot_conflict", "snapshot key is open with a different manifest")
		}
		if _, err := p.tx.Exec(`
UPDATE asset_ingest_snapshots
SET status='completed', accepted_chunks=$2, summary=$3::jsonb, completed_at=now()
WHERE id=$1 AND status='open'`, existingID, chunks, string(summaryRaw)); err != nil {
			return err
		}
		snapshotID = existingID
	default:
		return assetplane.IngestErrorf("snapshot_conflict", "snapshot key already exists in state %s", existingStatus)
	}
	// Only now that this snapshot is complete may it supersede older open
	// snapshots. Newer open snapshots from the same source stay untouched.
	if _, err := p.tx.Exec(`
UPDATE asset_ingest_snapshots
SET status='superseded', completed_at=now()
WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4
  AND status='open' AND id <> $5
  AND (started_at < $6 OR (started_at = $6 AND id < $5))`,
		p.scopeID, p.plane, p.sourceKind, p.sourceID, snapshotID, startedAt); err != nil {
		return err
	}
	return nil
}

// ConnectorSnapshotManifest describes one complete connector snapshot for
// callers that want to inspect or reconcile snapshot metadata.
type ConnectorSnapshotManifest struct {
	ID          int64          `json:"id"`
	Plane       string         `json:"plane"`
	SourceKind  string         `json:"source_kind"`
	SourceID    string         `json:"source_id"`
	SnapshotKey string         `json:"snapshot_key"`
	StartedAt   time.Time      `json:"started_at"`
	ChunkCount  int            `json:"chunk_count"`
	StaleKinds  []string       `json:"stale_kinds"`
	Status      string         `json:"status"`
	Accepted    int            `json:"accepted_chunks"`
	Summary     map[string]any `json:"summary"`
}

// ListConnectorSnapshots returns recent snapshot manifests for one owner scope
// and plane. It powers operator diagnostics and reconciliation checks.
func (svc *AssetIngestService) ListConnectorSnapshots(ownerScopeID int64, plane string, limit int) ([]ConnectorSnapshotManifest, error) {
	if svc == nil || svc.db == nil || ownerScopeID <= 0 {
		return nil, assetplane.IngestErrorf("invalid_scope", "owner scope is invalid")
	}
	plane = strings.ToLower(strings.TrimSpace(plane))
	if plane != "" && !assetplane.ValidPlane(plane) {
		return nil, assetplane.IngestErrorf("invalid_plane", "plane is invalid")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `
SELECT id, plane, source_kind, source_id, snapshot_key, started_at, chunk_count,
       array_to_json(stale_kinds)::text, status, accepted_chunks, summary
FROM asset_ingest_snapshots
WHERE owner_scope_id=$1`
	args := []any{ownerScopeID}
	if plane != "" {
		query += ` AND plane=$2`
		args = append(args, plane)
	}
	query += ` ORDER BY started_at DESC, id DESC LIMIT $` + ingestItoa(len(args)+1)
	args = append(args, limit)
	rows, err := svc.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ConnectorSnapshotManifest, 0, limit)
	for rows.Next() {
		var m ConnectorSnapshotManifest
		var rawKinds string
		var rawSummary []byte
		if err := rows.Scan(&m.ID, &m.Plane, &m.SourceKind, &m.SourceID, &m.SnapshotKey,
			&m.StartedAt, &m.ChunkCount, &rawKinds, &m.Status, &m.Accepted, &rawSummary); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(rawKinds), &m.StaleKinds)
		if len(rawSummary) > 0 {
			_ = json.Unmarshal(rawSummary, &m.Summary)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ApplyADSnapshot is the service-level entry point used by connector
// orchestration. It delegates to the existing AD structured writer while
// inheriting identity, claim and snapshot metadata coordination in the same
// transaction.
func (svc *AssetIngestService) ApplyADSnapshot(scopeID int64, src assetplane.SourceRuntime, snap *assetplane.ADSnapshot) (*AssetPlaneApplyResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	return svc.db.AssetPlanes().ApplyADSnapshot(scopeID, src, snap)
}

func (svc *AssetIngestService) ApplyEntraSnapshot(scopeID int64, src assetplane.SourceRuntime, snap *assetplane.EntraSnapshot) (*AssetPlaneApplyResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	return svc.db.AssetPlanes().ApplyEntraSnapshot(scopeID, src, snap)
}

func (svc *AssetIngestService) ApplyLocalIdentitySnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.LocalIdentitySnapshot) (*AssetPlaneApplyResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	return svc.db.AssetPlanes().ApplyLocalIdentitySnapshot(scopeID, hostRefID, src, snap)
}

func (svc *AssetIngestService) ApplyNATViewSnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.NATViewSnapshot) (*AssetPlaneApplyResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	return svc.db.AssetPlanes().ApplyNATViewSnapshot(scopeID, hostRefID, src, snap)
}

func (svc *AssetIngestService) ApplyDHCPLeaseSnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.DHCPLeaseSnapshot) (*AssetPlaneApplyResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	return svc.db.AssetPlanes().ApplyDHCPLeaseSnapshot(scopeID, hostRefID, src, snap)
}
