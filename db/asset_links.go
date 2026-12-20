package db

import (
	"database/sql"
	"fmt"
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
	Clues     []AssetRelationClue  `json:"clues"`
	Counts    AssetLinkCounts      `json:"counts"`
}

// AssetRelationClue is a next-step verification lead derived from relations
// that have evidence or a confirmed review verdict. It is always a lead, never
// a proven attack path.
type AssetRelationClue struct {
	RelationID   int64     `json:"relation_id"`
	RelationKind string    `json:"relation_kind"`
	OtherRefID   int64     `json:"other_ref_id"`
	OtherPlane   string    `json:"other_plane"`
	OtherKind    string    `json:"other_kind"`
	OtherName    string    `json:"other_name"`
	Confidence   float64   `json:"confidence"`
	Basis        string    `json:"basis"`
	LastSeen     time.Time `json:"last_seen"`
}

const assetLinkPreviewLimit = 50

// ExternalAssetRefScope returns the owner scope of an external asset's
// registry ref. It returns nil when the asset has no ref row yet.
func (s *AssetStore) ExternalAssetRefScope(assetID int64) (*AssetOwnerScope, error) {
	if assetID <= 0 {
		return nil, nil
	}
	var scopeID int64
	err := s.db.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1 ORDER BY id LIMIT 1`, assetID).Scan(&scopeID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scope, err := s.db.AssetPlanes().ownerScopeByID(scopeID)
	if err != nil {
		return nil, err
	}
	return &scope, nil
}

// AssetLinksForExternal resolves an external assets.id to its asset_refs row
// and returns the linked findings, tasks and cross-plane relations. It derives
// the owner scope from the ref itself; HTTP handlers that must authorize the
// caller pass an explicit scope to AssetLinksForExternalScoped.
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

// AssetLinksForExternalScoped is AssetLinksForExternal with an explicit owner
// scope and the include-rejected switch for relations.
func (s *AssetStore) AssetLinksForExternalScoped(assetID int64, legacyTaskIDs []int64, owner AssetOwnerScope, includeRejected bool) (*AssetLinks, error) {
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
	return s.AssetLinksForRefScoped(refID, legacyTaskIDs, owner, includeRejected)
}

// AssetLinksForRef returns the related findings, tasks and relations for one
// asset_refs row. legacyTaskIDs keeps legacy assets.task_ids links visible
// alongside task_asset_refs. The owner scope is taken from the ref itself and
// rejected relations are hidden; callers that already hold a request scope use
// AssetLinksForRefScoped.
func (s *AssetStore) AssetLinksForRef(refID int64, legacyTaskIDs []int64) (*AssetLinks, error) {
	if refID <= 0 {
		return newEmptyAssetLinks(), nil
	}
	var scopeID int64
	err := s.db.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE id=$1`, refID).Scan(&scopeID)
	if err == sql.ErrNoRows {
		return newEmptyAssetLinks(), nil
	}
	if err != nil {
		return nil, err
	}
	owner, err := s.db.AssetPlanes().ownerScopeByID(scopeID)
	if err != nil {
		return nil, err
	}
	return s.AssetLinksForRefScoped(refID, legacyTaskIDs, owner, false)
}

// AssetLinksForRefScoped returns the related findings, tasks and relations for
// one asset_refs row inside the given owner scope. Relation visibility uses the
// shared predicate: the relation's owner scope must be in scope, the
// counterpart endpoint must live in the same owner scope, and rejected review
// verdicts are hidden unless includeRejected is set.
func (s *AssetStore) AssetLinksForRefScoped(refID int64, legacyTaskIDs []int64, owner AssetOwnerScope, includeRejected bool) (*AssetLinks, error) {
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
	counterpartExpr := "CASE WHEN r.from_ref_id=$1 THEN r.to_ref_id ELSE r.from_ref_id END"
	relArgs := []any{refID}
	scopePred := appendOwnerScopePredicate("r.owner_scope_id", owner, &relArgs)
	visiblePred := assetRelationVisibleSQL("r", counterpartExpr, scopePred, includeRejected)
	if err := s.db.QueryRow(`SELECT count(*) FROM asset_relations r WHERE (r.from_ref_id=$1 OR r.to_ref_id=$1) AND `+visiblePred, relArgs...).Scan(&out.Counts.Relations); err != nil {
		return nil, err
	}
	relArgs = append(relArgs, assetLinkPreviewLimit)
	relRows, err := s.db.Query(fmt.Sprintf(`
SELECT r.id, r.relation_kind, r.direction, r.state, r.source_kind, r.source_id,
       r.confidence,
       CASE WHEN r.from_ref_id=$1 THEN 'outgoing' ELSE 'incoming' END AS endpoint_role,
       other.id, other.plane, other.kind,
       COALESCE(NULLIF(other.display_name,''), other.ref_key), other.local_id,
       r.last_seen, r.confirmed_at, (other.archived_at IS NOT NULL) AS other_archived,
       r.evidence, r.review_state, r.reviewed_by, r.reviewed_at, r.review_reason
FROM asset_relations r
JOIN asset_refs other
  ON other.id = %s
 AND other.owner_scope_id = r.owner_scope_id
WHERE (r.from_ref_id=$1 OR r.to_ref_id=$1) AND %s
ORDER BY r.last_seen DESC, r.id DESC
LIMIT $%d`, counterpartExpr, visiblePred, len(relArgs)), relArgs...)
	if err != nil {
		return nil, err
	}
	for relRows.Next() {
		var (
			rel         AssetPlaneRelation
			lastSeen    time.Time
			confirmed   sql.NullTime
			localID     sql.NullInt64
			evidenceRaw []byte
			reviewedAt  sql.NullTime
		)
		if err := relRows.Scan(&rel.RelationID, &rel.RelationKind, &rel.Direction, &rel.State, &rel.SourceKind, &rel.SourceID,
			&rel.Confidence, &rel.EndpointRole, &rel.OtherRefID, &rel.OtherPlane, &rel.OtherKind,
			&rel.OtherName, &localID, &lastSeen, &confirmed, &rel.OtherArchived,
			&evidenceRaw, &rel.ReviewState, &rel.ReviewedBy, &reviewedAt, &rel.ReviewReason); err != nil {
			relRows.Close()
			return nil, err
		}
		rel.LastSeen = lastSeen
		rel.ConfirmedAt = nullTimePtr(confirmed)
		rel.ReviewedAt = nullTimePtr(reviewedAt)
		rel.Evidence = sanitizeAssetRelationEvidence(evidenceRaw)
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
	out.Clues = deriveAssetRelationClues(out.Relations)
	return out, nil
}

const assetRelationClueMaxAge = 30 * 24 * time.Hour
const assetRelationClueMinConfidence = 0.7
const assetRelationClueLimit = 5

func deriveAssetRelationClues(relations []AssetPlaneRelation) []AssetRelationClue {
	clues := []AssetRelationClue{}
	now := time.Now()
	for _, rel := range relations {
		if rel.OtherArchived || rel.ReviewState == "rejected" || rel.State == "candidate" {
			continue
		}
		if rel.Confidence < assetRelationClueMinConfidence {
			continue
		}
		if rel.LastSeen.IsZero() || now.Sub(rel.LastSeen) > assetRelationClueMaxAge {
			continue
		}
		basis := ""
		switch {
		case rel.ReviewState == "confirmed":
			basis = "review_confirmed"
		case len(rel.Evidence) > 0:
			basis = "observed_with_evidence"
		default:
			continue
		}
		clues = append(clues, AssetRelationClue{
			RelationID: rel.RelationID, RelationKind: rel.RelationKind,
			OtherRefID: rel.OtherRefID, OtherPlane: rel.OtherPlane, OtherKind: rel.OtherKind,
			OtherName: rel.OtherName, Confidence: rel.Confidence, Basis: basis, LastSeen: rel.LastSeen,
		})
		if len(clues) >= assetRelationClueLimit {
			break
		}
	}
	return clues
}

func newEmptyAssetLinks() *AssetLinks {
	return &AssetLinks{
		Findings:  []AssetLinkFinding{},
		Tasks:     []AssetLinkTask{},
		Relations: []AssetPlaneRelation{},
		Clues:     []AssetRelationClue{},
	}
}
