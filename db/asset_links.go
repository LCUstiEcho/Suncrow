package db

import (
	"database/sql"
	"time"
)

// AssetLinkFinding is the compact finding summary shown next to an asset.
type AssetLinkFinding struct {
	ID                 int64     `json:"id"`
	Name               string    `json:"name"`
	Severity           string    `json:"severity"`
	Status             string    `json:"status"`
	VerificationStatus string    `json:"verification_status,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// AssetLinkTask is the compact task summary shown next to an asset.
type AssetLinkTask struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Role   string `json:"role,omitempty"`
}

// AssetLinkCounts are the untruncated totals for an asset's related items.
type AssetLinkCounts struct {
	Findings  int `json:"findings"`
	Tasks     int `json:"tasks"`
	Relations int `json:"relations"`
}

// AssetLinks is the related-findings/tasks/relations payload shared by the
// external asset detail and the intranet/cloud plane detail.
type AssetLinks struct {
	RefID     int64                `json:"ref_id,omitempty"`
	Findings  []AssetLinkFinding   `json:"findings"`
	Tasks     []AssetLinkTask      `json:"tasks"`
	Relations []AssetPlaneRelation `json:"relations"`
	Counts    AssetLinkCounts      `json:"counts"`
}

const assetLinkPreviewLimit = 50

// AssetLinksForExternal resolves an external assets.id to its asset_refs row
// and returns the linked findings, tasks and cross-plane relations.
func (s *AssetStore) AssetLinksForExternal(assetID int64, legacyTaskIDs []int64) (*AssetLinks, error) {
	if assetID <= 0 {
		return newEmptyAssetLinks(), nil
	}
	var refID int64
	err := s.db.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1 ORDER BY id LIMIT 1`, assetID).Scan(&refID)
	if err == sql.ErrNoRows {
		return newEmptyAssetLinks(), nil
	}
	if err != nil {
		return nil, err
	}
	return s.AssetLinksForRef(refID, legacyTaskIDs)
}

// AssetLinksForRef returns the related findings, tasks and relations for one
// asset_refs row. legacyTaskIDs keeps legacy assets.task_ids links visible
// alongside task_asset_refs.
func (s *AssetStore) AssetLinksForRef(refID int64, legacyTaskIDs []int64) (*AssetLinks, error) {
	out := newEmptyAssetLinks()
	if refID <= 0 {
		return out, nil
	}
	out.RefID = refID

	if err := s.db.QueryRow(`SELECT count(*) FROM finding_asset_refs WHERE asset_ref_id=$1`, refID).Scan(&out.Counts.Findings); err != nil {
		return nil, err
	}
	findingRows, err := s.db.Query(`
SELECT f.id, COALESCE(NULLIF(f.name,''), f.vulnclass), f.severity, f.status, f.verification_status, f.created_at
FROM finding_asset_refs far
JOIN findings f ON f.id = far.finding_id
WHERE far.asset_ref_id = $1
ORDER BY f.created_at DESC, f.id DESC
LIMIT $2`, refID, assetLinkPreviewLimit)
	if err != nil {
		return nil, err
	}
	for findingRows.Next() {
		var item AssetLinkFinding
		if err := findingRows.Scan(&item.ID, &item.Name, &item.Severity, &item.Status, &item.VerificationStatus, &item.CreatedAt); err != nil {
			findingRows.Close()
			return nil, err
		}
		out.Findings = append(out.Findings, item)
	}
	if err := findingRows.Close(); err != nil {
		return nil, err
	}
	if err := findingRows.Err(); err != nil {
		return nil, err
	}

	if err := s.db.QueryRow(`
SELECT count(*) FROM (
    SELECT task_id AS id FROM task_asset_refs WHERE asset_ref_id = $1
    UNION
    SELECT unnest($2::bigint[]) AS id
) u
JOIN tasks t ON t.id = u.id AND t.deleted_at IS NULL`, refID, legacyTaskIDs).Scan(&out.Counts.Tasks); err != nil {
		return nil, err
	}
	taskRows, err := s.db.Query(`
SELECT t.id, COALESCE(NULLIF(t.name,''), t.description), t.status, COALESCE(string_agg(DISTINCT tr.role, ','), '')
FROM task_asset_refs tr
JOIN tasks t ON t.id = tr.task_id
WHERE tr.asset_ref_id = $1 AND t.deleted_at IS NULL
GROUP BY t.id, t.name, t.description, t.status
ORDER BY t.id DESC
LIMIT $2`, refID, assetLinkPreviewLimit)
	if err != nil {
		return nil, err
	}
	seenTasks := map[int64]bool{}
	for taskRows.Next() {
		var item AssetLinkTask
		if err := taskRows.Scan(&item.ID, &item.Name, &item.Status, &item.Role); err != nil {
			taskRows.Close()
			return nil, err
		}
		seenTasks[item.ID] = true
		out.Tasks = append(out.Tasks, item)
	}
	if err := taskRows.Close(); err != nil {
		return nil, err
	}
	if err := taskRows.Err(); err != nil {
		return nil, err
	}
	if len(legacyTaskIDs) > 0 && len(out.Tasks) < assetLinkPreviewLimit {
		legacyRows, err := s.db.Query(`
SELECT id, COALESCE(NULLIF(name,''), description), status
FROM tasks
WHERE id = ANY($1::bigint[]) AND deleted_at IS NULL
ORDER BY id DESC
LIMIT $2`, legacyTaskIDs, assetLinkPreviewLimit)
		if err != nil {
			return nil, err
		}
		for legacyRows.Next() {
			var item AssetLinkTask
			if err := legacyRows.Scan(&item.ID, &item.Name, &item.Status); err != nil {
				legacyRows.Close()
				return nil, err
			}
			if seenTasks[item.ID] || len(out.Tasks) >= assetLinkPreviewLimit {
				continue
			}
			seenTasks[item.ID] = true
			out.Tasks = append(out.Tasks, item)
		}
		if err := legacyRows.Close(); err != nil {
			return nil, err
		}
		if err := legacyRows.Err(); err != nil {
			return nil, err
		}
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 OR to_ref_id=$1`, refID).Scan(&out.Counts.Relations); err != nil {
		return nil, err
	}
	relRows, err := s.db.Query(`
SELECT r.relation_kind, r.direction, r.state, r.source_kind, r.source_id,
       r.confidence,
       CASE WHEN r.from_ref_id=$1 THEN 'outgoing' ELSE 'incoming' END AS endpoint_role,
       other.id, other.plane, other.kind,
       COALESCE(NULLIF(other.display_name,''), other.ref_key), other.local_id,
       r.last_seen, r.confirmed_at, (other.archived_at IS NOT NULL) AS other_archived
FROM asset_relations r
JOIN asset_refs other
  ON other.id = CASE WHEN r.from_ref_id=$1 THEN r.to_ref_id ELSE r.from_ref_id END
WHERE r.from_ref_id=$1 OR r.to_ref_id=$1
ORDER BY r.last_seen DESC, r.id DESC
LIMIT $2`, refID, assetLinkPreviewLimit)
	if err != nil {
		return nil, err
	}
	for relRows.Next() {
		var (
			rel       AssetPlaneRelation
			lastSeen  time.Time
			confirmed sql.NullTime
			localID   sql.NullInt64
		)
		if err := relRows.Scan(&rel.RelationKind, &rel.Direction, &rel.State, &rel.SourceKind, &rel.SourceID,
			&rel.Confidence, &rel.EndpointRole, &rel.OtherRefID, &rel.OtherPlane, &rel.OtherKind,
			&rel.OtherName, &localID, &lastSeen, &confirmed, &rel.OtherArchived); err != nil {
			relRows.Close()
			return nil, err
		}
		rel.LastSeen = lastSeen
		rel.ConfirmedAt = nullTimePtr(confirmed)
		if localID.Valid {
			value := localID.Int64
			rel.OtherLocalID = &value
		}
		out.Relations = append(out.Relations, rel)
	}
	if err := relRows.Close(); err != nil {
		return nil, err
	}
	if err := relRows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func newEmptyAssetLinks() *AssetLinks {
	return &AssetLinks{
		Findings:  []AssetLinkFinding{},
		Tasks:     []AssetLinkTask{},
		Relations: []AssetPlaneRelation{},
	}
}
