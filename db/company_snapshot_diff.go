package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"
)

// CompanySnapshotEntity is one frozen asset fact stored with a snapshot.
type CompanySnapshotEntity struct {
	RefID         int64
	Plane         string
	Kind          string
	Name          string
	OwnerScopeID  int64
	MissingFields []string
	LastSeen      *time.Time
	Stale         bool
	Sources       []string
	RiskActive    int
	RiskPending   int
	RiskClosed    int
}

// CompanySnapshotEntityChange is one structured difference between two
// snapshots. The same entity can appear more than once when more than one
// dimension changed (for example coverage and risk state).
type CompanySnapshotEntityChange struct {
	RefID         int64      `json:"ref_id"`
	Plane         string     `json:"plane"`
	Kind          string     `json:"kind,omitempty"`
	Name          string     `json:"name"`
	ChangeKind    string     `json:"change_kind"`
	Before        string     `json:"before,omitempty"`
	After         string     `json:"after,omitempty"`
	MissingBefore []string   `json:"missing_before,omitempty"`
	MissingAfter  []string   `json:"missing_after,omitempty"`
	SourcesBefore []string   `json:"sources_before,omitempty"`
	SourcesAfter  []string   `json:"sources_after,omitempty"`
	RiskBefore    string     `json:"risk_before,omitempty"`
	RiskAfter     string     `json:"risk_after,omitempty"`
	StaleBefore   bool       `json:"stale_before,omitempty"`
	StaleAfter    bool       `json:"stale_after,omitempty"`
	LastSeen      *time.Time `json:"last_seen,omitempty"`
}

// CompanySnapshotDiff is the bounded, structured diff of two snapshots.
type CompanySnapshotDiff struct {
	CompanyID      int64                          `json:"company_id"`
	FromSnapshotID int64                          `json:"from_snapshot_id"`
	ToSnapshotID   int64                          `json:"to_snapshot_id"`
	FromCapturedAt time.Time                      `json:"from_captured_at"`
	ToCapturedAt   time.Time                      `json:"to_captured_at"`
	Available      bool                           `json:"available"`
	Reason         string                         `json:"reason,omitempty"`
	Counts         map[string]int                 `json:"counts"`
	Items          []CompanySnapshotEntityChange  `json:"items"`
	Total          int                            `json:"total"`
	Limit          int                            `json:"limit"`
	Truncated      bool                           `json:"truncated,omitempty"`
}

const companySnapshotDiffDefaultLimit = 200
const companySnapshotDiffMaxLimit = 500

// snapshotEntityRows loads the current per-entity facts for a company across
// all three planes in the same shape a snapshot freezes.
func (s *AssetStore) snapshotEntityRows(ctx context.Context, companyID int64) ([]CompanySnapshotEntity, error) {
	scope, err := s.db.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if errors.Is(err, ErrAssetOwnerScopeNotFound) {
		return []CompanySnapshotEntity{}, nil
	}
	if err != nil {
		return nil, err
	}
	entities := []CompanySnapshotEntity{}
	external, err := s.snapshotExternalEntities(ctx, scope.ID)
	if err != nil {
		return nil, err
	}
	entities = append(entities, external...)
	for _, plane := range []string{AssetPlaneIntranet, AssetPlaneCloud} {
		items, err := s.snapshotDirectoryEntities(ctx, scope.ID, plane)
		if err != nil {
			return nil, err
		}
		entities = append(entities, items...)
	}
	risk, err := s.snapshotRiskStates(ctx, scope.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range entities {
		if state, ok := risk[entities[i].RefID]; ok {
			entities[i].RiskActive = state.active
			entities[i].RiskPending = state.pending
			entities[i].RiskClosed = state.closed
		}
		if entities[i].LastSeen == nil {
			entities[i].Stale = true
			continue
		}
		entities[i].Stale = now.Sub(*entities[i].LastSeen) >= time.Duration(AssetFreshnessStaleDays)*24*time.Hour
	}
	return entities, nil
}

func (s *AssetStore) snapshotExternalEntities(ctx context.Context, scopeID int64) ([]CompanySnapshotEntity, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT r.id, COALESCE(NULLIF(a.type,''),'asset'),
       COALESCE(NULLIF(a.domain,''), NULLIF(a.ip,''), NULLIF(a.url,''), r.ref_key),
       r.owner_scope_id, r.last_seen,
       COALESCE((SELECT array_agg(DISTINCT p.source_kind)
                 FROM asset_provenance p WHERE p.asset_id=r.local_id),'{}')::text,
       CASE WHEN COALESCE(a.quality,'ok') <> 'ok'
            THEN '["quality_suspicious"]' ELSE '[]' END
FROM asset_refs r
JOIN assets a ON a.id=r.local_id
WHERE r.plane='external' AND r.owner_scope_id=$1
  AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL`, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompanySnapshotEntity{}
	for rows.Next() {
		var item CompanySnapshotEntity
		var sourcesJSON, missingJSON string
		if err := rows.Scan(&item.RefID, &item.Kind, &item.Name, &item.OwnerScopeID, &item.LastSeen, &sourcesJSON, &missingJSON); err != nil {
			return nil, err
		}
		item.Plane = AssetPlaneExternal
		item.Sources = decodeJSONStringArray(sourcesJSON)
		item.MissingFields = decodeJSONStringArray(missingJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *AssetStore) snapshotDirectoryEntities(ctx context.Context, scopeID int64, plane string) ([]CompanySnapshotEntity, error) {
	union, err := s.db.AssetPlanes().itemUnion(plane)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT q.ref_id, q.kind, q.name, q.owner_scope_id, q.last_seen,
       COALESCE(q.sources_json,'[]'), COALESCE(q.missing_json,'[]')
FROM (`+union+`) q
JOIN asset_refs r ON r.id=q.ref_id
WHERE q.owner_scope_id=$1 AND q.status <> 'deleted'
  AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL`, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompanySnapshotEntity{}
	for rows.Next() {
		var item CompanySnapshotEntity
		var sourcesJSON, missingJSON string
		if err := rows.Scan(&item.RefID, &item.Kind, &item.Name, &item.OwnerScopeID, &item.LastSeen, &sourcesJSON, &missingJSON); err != nil {
			return nil, err
		}
		item.Plane = plane
		item.Sources = decodeJSONStringArray(sourcesJSON)
		item.MissingFields = decodeJSONStringArray(missingJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

type snapshotRiskState struct {
	active  int
	pending int
	closed  int
}

func (s *AssetStore) snapshotRiskStates(ctx context.Context, scopeID int64) (map[int64]snapshotRiskState, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT m.asset_ref_id,
       count(*) FILTER (WHERE m.active),
       count(*) FILTER (WHERE m.active AND m.triage_state IN ('pending_review','in_review')),
       count(*) FILTER (WHERE m.active AND m.triage_state IN ('ignored','closed'))
FROM risk_intel_matches m
JOIN asset_refs r ON r.id=m.asset_ref_id
WHERE r.owner_scope_id=$1
GROUP BY m.asset_ref_id`, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]snapshotRiskState{}
	for rows.Next() {
		var refID int64
		var state snapshotRiskState
		if err := rows.Scan(&refID, &state.active, &state.pending, &state.closed); err != nil {
			return nil, err
		}
		out[refID] = state
	}
	return out, rows.Err()
}

func insertCompanySnapshotEntities(ctx context.Context, tx *sql.Tx, snapshotID, companyID int64, entities []CompanySnapshotEntity) error {
	for _, item := range entities {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO company_asset_snapshot_entities(
    snapshot_id, company_id, ref_id, plane, kind, name, owner_scope_id,
    missing_fields, last_seen, stale, sources, risk_active, risk_pending, risk_closed
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::text[],$9,$10,$11::text[],$12,$13,$14)
ON CONFLICT (snapshot_id, ref_id) DO NOTHING`,
			snapshotID, companyID, item.RefID, item.Plane, item.Kind, item.Name, item.OwnerScopeID,
			marshalStringArray(item.MissingFields), item.LastSeen, item.Stale,
			marshalStringArray(item.Sources), item.RiskActive, item.RiskPending, item.RiskClosed,
		); err != nil {
			return err
		}
	}
	return nil
}

func loadCompanySnapshotEntities(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, snapshotID int64) ([]CompanySnapshotEntity, error) {
	rows, err := q.QueryContext(ctx, `
SELECT ref_id, plane, kind, name, owner_scope_id,
       COALESCE(array_to_json(missing_fields)::text,'[]'), last_seen, stale,
       COALESCE(array_to_json(sources)::text,'[]'), risk_active, risk_pending, risk_closed
FROM company_asset_snapshot_entities
WHERE snapshot_id=$1
ORDER BY ref_id`, snapshotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompanySnapshotEntity{}
	for rows.Next() {
		var item CompanySnapshotEntity
		var missingJSON, sourcesJSON string
		if err := rows.Scan(&item.RefID, &item.Plane, &item.Kind, &item.Name, &item.OwnerScopeID,
			&missingJSON, &item.LastSeen, &item.Stale, &sourcesJSON,
			&item.RiskActive, &item.RiskPending, &item.RiskClosed); err != nil {
			return nil, err
		}
		item.MissingFields = decodeJSONStringArray(missingJSON)
		item.Sources = decodeJSONStringArray(sourcesJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func sortedStrings(items []string) []string {
	out := append([]string{}, items...)
	sort.Strings(out)
	return out
}

func sameStringSet(a, b []string) bool {
	left, right := sortedStrings(a), sortedStrings(b)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func snapshotRiskLabel(active, pending, closed int) string {
	if active == 0 && pending == 0 && closed == 0 {
		return ""
	}
	return fmt.Sprintf("active:%d,pending:%d,closed:%d", active, pending, closed)
}

// diffSnapshotEntities compares two frozen entity sets. Entities that vanished
// from the company are checked against live asset_refs so a transfer to another
// company is reported as owner_changed rather than a plain disappearance.
func (s *AssetStore) diffSnapshotEntities(ctx context.Context, companyScopeID int64, earlier, later []CompanySnapshotEntity) ([]CompanySnapshotEntityChange, error) {
	old := make(map[int64]CompanySnapshotEntity, len(earlier))
	for _, item := range earlier {
		old[item.RefID] = item
	}
	seen := make(map[int64]bool, len(later))
	items := []CompanySnapshotEntityChange{}
	for _, item := range later {
		seen[item.RefID] = true
		prev, ok := old[item.RefID]
		if !ok {
			items = append(items, CompanySnapshotEntityChange{
				RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
				ChangeKind: "added", MissingAfter: item.MissingFields,
				SourcesAfter: sortedStrings(item.Sources),
				RiskAfter:    snapshotRiskLabel(item.RiskActive, item.RiskPending, item.RiskClosed),
				StaleAfter:   item.Stale, LastSeen: item.LastSeen,
			})
			continue
		}
		if !sameStringSet(prev.MissingFields, item.MissingFields) {
			items = append(items, CompanySnapshotEntityChange{
				RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
				ChangeKind: "coverage_changed",
				MissingBefore: prev.MissingFields, MissingAfter: item.MissingFields,
				LastSeen: item.LastSeen,
			})
		}
		if prev.Stale != item.Stale {
			kind := "expired"
			if prev.Stale && !item.Stale {
				kind = "freshness_restored"
			}
			items = append(items, CompanySnapshotEntityChange{
				RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
				ChangeKind: kind, StaleBefore: prev.Stale, StaleAfter: item.Stale,
				LastSeen: item.LastSeen,
			})
		}
		beforeRisk := snapshotRiskLabel(prev.RiskActive, prev.RiskPending, prev.RiskClosed)
		afterRisk := snapshotRiskLabel(item.RiskActive, item.RiskPending, item.RiskClosed)
		if beforeRisk != afterRisk {
			items = append(items, CompanySnapshotEntityChange{
				RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
				ChangeKind: "risk_changed", RiskBefore: beforeRisk, RiskAfter: afterRisk,
				LastSeen: item.LastSeen,
			})
		}
		if !sameStringSet(prev.Sources, item.Sources) {
			items = append(items, CompanySnapshotEntityChange{
				RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
				ChangeKind: "source_changed",
				SourcesBefore: sortedStrings(prev.Sources), SourcesAfter: sortedStrings(item.Sources),
				LastSeen: item.LastSeen,
			})
		}
	}
	removed := []CompanySnapshotEntity{}
	for _, item := range earlier {
		if !seen[item.RefID] {
			removed = append(removed, item)
		}
	}
	for _, item := range removed {
		change := CompanySnapshotEntityChange{
			RefID: item.RefID, Plane: item.Plane, Kind: item.Kind, Name: item.Name,
			ChangeKind: "removed", MissingBefore: item.MissingFields,
			SourcesBefore: sortedStrings(item.Sources),
			RiskBefore:    snapshotRiskLabel(item.RiskActive, item.RiskPending, item.RiskClosed),
			StaleBefore:   item.Stale, LastSeen: item.LastSeen,
		}
		var currentScope sql.NullInt64
		var archived sql.NullTime
		err := s.db.QueryRowContext(ctx, `
SELECT owner_scope_id, archived_at FROM asset_refs WHERE id=$1`, item.RefID).Scan(&currentScope, &archived)
		if err == nil && currentScope.Valid && !archived.Valid && currentScope.Int64 != companyScopeID {
			change.ChangeKind = "owner_changed"
			change.Before = fmt.Sprintf("scope:%d", companyScopeID)
			change.After = fmt.Sprintf("scope:%d", currentScope.Int64)
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		items = append(items, change)
	}
	return items, nil
}

// DiffCompanyAssetSnapshots returns the structured diff between two snapshots
// of one company. Legacy snapshots captured before entity facts existed degrade
// to available=false instead of pretending nothing changed.
func (s *AssetStore) DiffCompanyAssetSnapshots(ctx context.Context, companyID, fromID, toID int64, limit int) (*CompanySnapshotDiff, error) {
	if companyID <= 0 || fromID <= 0 || toID <= 0 {
		return nil, fmt.Errorf("invalid snapshot diff request")
	}
	if fromID == toID {
		return nil, fmt.Errorf("choose two different snapshots")
	}
	if limit <= 0 {
		limit = companySnapshotDiffDefaultLimit
	}
	if limit > companySnapshotDiffMaxLimit {
		limit = companySnapshotDiffMaxLimit
	}
	from, err := s.GetCompanyAssetSnapshot(companyID, fromID)
	if err != nil {
		return nil, err
	}
	to, err := s.GetCompanyAssetSnapshot(companyID, toID)
	if err != nil {
		return nil, err
	}
	if from == nil || to == nil {
		return nil, ErrCompanyAssetSnapshotNotFound
	}
	fromEntities, err := loadCompanySnapshotEntities(ctx, s.db, fromID)
	if err != nil {
		return nil, err
	}
	toEntities, err := loadCompanySnapshotEntities(ctx, s.db, toID)
	if err != nil {
		return nil, err
	}
	out := &CompanySnapshotDiff{
		CompanyID: companyID, FromSnapshotID: fromID, ToSnapshotID: toID,
		FromCapturedAt: from.CreatedAt, ToCapturedAt: to.CreatedAt,
		Counts: map[string]int{}, Items: []CompanySnapshotEntityChange{}, Limit: limit,
	}
	if len(fromEntities) == 0 || len(toEntities) == 0 {
		out.Available = false
		out.Reason = "legacy_snapshot_without_entity_facts"
		return out, nil
	}
	scopeID := int64(0)
	if scope, scopeErr := s.db.AssetPlanes().ResolveOwnerScope("", companyID, false); scopeErr == nil {
		scopeID = scope.ID
	} else if !errors.Is(scopeErr, ErrAssetOwnerScopeNotFound) {
		return nil, scopeErr
	}
	all, err := s.diffSnapshotEntities(ctx, scopeID, fromEntities, toEntities)
	if err != nil {
		return nil, err
	}
	out.Available = true
	out.Total = len(all)
	for _, item := range all {
		out.Counts[item.ChangeKind]++
	}
	if len(all) > limit {
		out.Truncated = true
		all = all[:limit]
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].ChangeKind != all[j].ChangeKind {
			return all[i].ChangeKind < all[j].ChangeKind
		}
		return all[i].RefID < all[j].RefID
	})
	out.Items = all
	return out, nil
}

// ErrCompanyAssetSnapshotNotFound is returned when a snapshot is missing or
// belongs to another company.
var ErrCompanyAssetSnapshotNotFound = errors.New("company asset snapshot not found")
