package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const MaxFindingAssetRefs = 100

// AssetRefSummary is the cross-plane identity attached to findings, tasks and
// AI-facing read models. It deliberately contains no evidence bodies or
// secrets.
type AssetRefSummary struct {
	RefID        int64      `json:"ref_id"`
	OwnerScopeID int64      `json:"owner_scope_id,omitempty"`
	OwnerScope   string     `json:"owner_scope,omitempty"`
	Plane        string     `json:"plane"`
	Kind         string     `json:"kind"`
	RefKey       string     `json:"ref_key,omitempty"`
	Name         string     `json:"name"`
	ArchivedAt   *time.Time `json:"archived_at,omitempty"`
}

type TaskAssetRef struct {
	AssetRefSummary
	TaskID     int64  `json:"task_id"`
	Role       string `json:"role"`
	SourceKind string `json:"source_kind"`
}

func normalizeAssetRefIDs(ids []int64) ([]int64, error) {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, fmt.Errorf("asset_ref_ids must contain positive integers")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > MaxFindingAssetRefs {
			return nil, fmt.Errorf("asset_ref_ids accepts at most %d references", MaxFindingAssetRefs)
		}
	}
	return out, nil
}

func validateFindingAssetRefIDsTx(tx *sql.Tx, taskID int64, ids []int64) ([]int64, error) {
	normalized, err := normalizeAssetRefIDs(ids)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return normalized, nil
	}
	if taskID <= 0 {
		var found int
		if err := tx.QueryRow(`SELECT count(*) FROM asset_refs WHERE id=ANY($1::bigint[])`, normalized).Scan(&found); err != nil {
			return nil, err
		}
		if found != len(normalized) {
			return nil, errors.New("one or more asset_ref_ids do not exist")
		}
		return normalized, nil
	}
	var found int
	if err := tx.QueryRow(`
SELECT count(*)
FROM asset_refs r
WHERE r.id = ANY($2::bigint[])
  AND (
      EXISTS (
          SELECT 1 FROM task_scope ts
          JOIN asset_owner_scopes s ON s.kind='company' AND s.company_id=ts.company_id
          WHERE ts.task_id=$1 AND ts.kind='company' AND ts.approved_by_operator=true
            AND s.id=r.owner_scope_id
      )
      OR EXISTS (
          SELECT 1 FROM task_asset_refs tr
          WHERE tr.task_id=$1 AND tr.asset_ref_id=r.id
      )
  )`, taskID, normalized).Scan(&found); err != nil {
		return nil, err
	}
	if found != len(normalized) {
		return nil, errors.New("asset_ref_ids must exist and belong to this task's company scope or task assets")
	}
	return normalized, nil
}

// ValidateTaskAssetRefIDs normalizes ref IDs and enforces the task's approved
// company scope (or explicit task_asset_refs membership). taskID <= 0 only
// checks existence.
func (d *DB) ValidateTaskAssetRefIDs(taskID int64, ids []int64) ([]int64, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	normalized, err := validateFindingAssetRefIDsTx(tx, taskID, ids)
	if err != nil {
		return nil, err
	}
	return normalized, tx.Commit()
}

func (a *AssetStore) ValidateTaskAssetRefIDs(taskID int64, ids []int64) ([]int64, error) {
	if a == nil || a.db == nil {
		return nil, errors.New("asset store not available")
	}
	return a.db.ValidateTaskAssetRefIDs(taskID, ids)
}

// AssetRefSummaries resolves cross-plane reference IDs for API and agent
// read models. Missing IDs are omitted.
func (d *DB) AssetRefSummaries(ids []int64) ([]AssetRefSummary, error) {
	normalized, err := normalizeAssetRefIDs(ids)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return []AssetRefSummary{}, nil
	}
	rows, err := d.Query(`
SELECT r.id, r.owner_scope_id,
       CASE WHEN s.kind='company' THEN 'company:' || s.company_id::text ELSE 'unassigned' END,
       r.plane, r.kind, r.ref_key, COALESCE(NULLIF(r.display_name, ''), r.ref_key), r.archived_at
FROM asset_refs r
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
WHERE r.id = ANY($1::bigint[])
ORDER BY CASE WHEN r.plane='external' THEN 0 ELSE 1 END, r.id`, normalized)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AssetRefSummary, 0, len(normalized))
	for rows.Next() {
		var ref AssetRefSummary
		var archivedAt sql.NullTime
		if err := rows.Scan(&ref.RefID, &ref.OwnerScopeID, &ref.OwnerScope,
			&ref.Plane, &ref.Kind, &ref.RefKey, &ref.Name, &archivedAt); err != nil {
			return nil, err
		}
		ref.ArchivedAt = nullTimePtr(archivedAt)
		out = append(out, ref)
	}
	return out, rows.Err()
}

func insertFindingAssetRefs(q interface {
	Exec(query string, args ...any) (sql.Result, error)
}, findingID int64, refIDs []int64, sourceKind string) error {
	if findingID <= 0 || len(refIDs) == 0 {
		return nil
	}
	if sourceKind == "" {
		sourceKind = "agent"
	}
	for _, refID := range refIDs {
		if refID <= 0 {
			return errors.New("asset ref id must be positive")
		}
		if _, err := q.Exec(`
INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind)
VALUES ($1,$2,$3)
ON CONFLICT (finding_id, asset_ref_id) DO NOTHING`, findingID, refID, sourceKind); err != nil {
			return err
		}
	}
	return nil
}

const findingRefSelect = `
SELECT far.finding_id, r.id, r.owner_scope_id,
       CASE WHEN s.kind='company' THEN 'company:' || s.company_id::text ELSE 'unassigned' END,
       r.plane, r.kind, r.ref_key, COALESCE(NULLIF(r.display_name, ''), r.ref_key), r.archived_at
FROM finding_asset_refs far
JOIN asset_refs r ON r.id=far.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
WHERE far.finding_id = ANY($1::bigint[])
ORDER BY far.finding_id, CASE WHEN r.plane='external' THEN 0 ELSE 1 END, r.id`

func (d *DB) findingRefsByIDs(ids []int64) (map[int64][]AssetRefSummary, error) {
	out := map[int64][]AssetRefSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Query(findingRefSelect, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var findingID int64
		var ref AssetRefSummary
		var archivedAt sql.NullTime
		if err := rows.Scan(&findingID, &ref.RefID, &ref.OwnerScopeID, &ref.OwnerScope,
			&ref.Plane, &ref.Kind, &ref.RefKey, &ref.Name, &archivedAt); err != nil {
			return nil, err
		}
		ref.ArchivedAt = nullTimePtr(archivedAt)
		out[findingID] = append(out[findingID], ref)
	}
	return out, rows.Err()
}

func (d *DB) hydrateFindingRefs(findings []*DBFinding) error {
	if len(findings) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(findings))
	for _, finding := range findings {
		if finding != nil {
			ids = append(ids, finding.ID)
		}
	}
	refs, err := d.findingRefsByIDs(ids)
	if err != nil {
		return err
	}
	for _, finding := range findings {
		if finding != nil {
			finding.AssetRefs = refs[finding.ID]
		}
	}
	return nil
}

func (d *DB) ListTaskAssetRefs(taskID int64) ([]TaskAssetRef, error) {
	if taskID <= 0 {
		return []TaskAssetRef{}, nil
	}
	rows, err := d.Query(`
SELECT tr.task_id, r.id, r.owner_scope_id,
       CASE WHEN s.kind='company' THEN 'company:' || s.company_id::text ELSE 'unassigned' END,
       r.plane, r.kind, r.ref_key, COALESCE(NULLIF(r.display_name, ''), r.ref_key),
       r.archived_at, tr.role, COALESCE(NULLIF(tr.source_kind, ''), 'system')
FROM task_asset_refs tr
JOIN asset_refs r ON r.id=tr.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
WHERE tr.task_id=$1
ORDER BY tr.created_at, r.id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TaskAssetRef, 0)
	for rows.Next() {
		var item TaskAssetRef
		var archivedAt sql.NullTime
		if err := rows.Scan(&item.TaskID, &item.RefID, &item.OwnerScopeID, &item.OwnerScope,
			&item.Plane, &item.Kind, &item.RefKey, &item.Name, &archivedAt, &item.Role, &item.SourceKind); err != nil {
			return nil, err
		}
		item.ArchivedAt = nullTimePtr(archivedAt)
		out = append(out, item)
	}
	return out, rows.Err()
}
