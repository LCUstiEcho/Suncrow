package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// CompanyAssetSnapshotNoteMaxRunes bounds the operator note on a snapshot.
	CompanyAssetSnapshotNoteMaxRunes = 500
	companyAssetSnapshotDefaultLimit = 50
	companyAssetSnapshotMaxLimit     = 100
	companyAssetSnapshotMissingTopN  = 10
)

// ErrCompanyAssetSnapshotNoteTooLong is returned when a snapshot note exceeds
// CompanyAssetSnapshotNoteMaxRunes characters.
var ErrCompanyAssetSnapshotNoteTooLong = errors.New("snapshot note exceeds 500 characters")

// CompanyAssetSnapshotPlanes is the three-plane asset count frozen in a
// snapshot. All numbers exclude archived and merged refs and match the
// coverage block of the same snapshot.
type CompanyAssetSnapshotPlanes struct {
	External int `json:"external"`
	Intranet int `json:"intranet"`
	Cloud    int `json:"cloud"`
	Total    int `json:"total"`
}

// CompanyAssetSnapshotMissingTop lists the intranet / cloud items with the
// most missing identifying fields at snapshot time.
type CompanyAssetSnapshotMissingTop struct {
	Intranet []AssetPlaneGapItem `json:"intranet"`
	Cloud    []AssetPlaneGapItem `json:"cloud"`
}

// CompanyAssetSnapshotSummary is the frozen aggregate stored per snapshot.
type CompanyAssetSnapshotSummary struct {
	Planes     CompanyAssetSnapshotPlanes     `json:"planes"`
	Priority   *AssetPriorityBandCounts       `json:"priority"`
	Relations  []AssetPlaneRelationStat       `json:"relations"`
	Coverage   CompanyAssetCoverageSet        `json:"coverage"`
	MissingTop CompanyAssetSnapshotMissingTop `json:"missing_top"`
}

// CompanyAssetSnapshot is one immutable company-level point-in-time snapshot.
type CompanyAssetSnapshot struct {
	ID        int64                       `json:"id"`
	CompanyID int64                       `json:"company_id"`
	CreatedBy string                      `json:"created_by"`
	CreatedAt time.Time                   `json:"created_at"`
	Note      string                      `json:"note"`
	Summary   CompanyAssetSnapshotSummary `json:"summary"`
}

func emptyCompanyAssetSnapshotSummary() CompanyAssetSnapshotSummary {
	return CompanyAssetSnapshotSummary{
		Priority:  &AssetPriorityBandCounts{},
		Relations: []AssetPlaneRelationStat{},
		Coverage: CompanyAssetCoverageSet{
			External: CompanyAssetCoverage{GapBasis: "quality_suspicious", ObservationTimeSource: "asset_provenance.retrieved_at"},
			Intranet: CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
			Cloud:    CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
		},
		MissingTop: CompanyAssetSnapshotMissingTop{
			Intranet: []AssetPlaneGapItem{},
			Cloud:    []AssetPlaneGapItem{},
		},
	}
}

// ValidateCompanyAssetSnapshotNote checks the operator note length.
func ValidateCompanyAssetSnapshotNote(note string) error {
	if utf8.RuneCountInString(note) > CompanyAssetSnapshotNoteMaxRunes {
		return ErrCompanyAssetSnapshotNoteTooLong
	}
	return nil
}

// BuildCompanyAssetSnapshotSummary freezes the company-level asset picture.
// Counts default to excluding archived and merged refs. External coverage
// counts every live asset of the company (suspicious quality included, as on
// the analytics coverage card); the priority distribution counts quality=ok
// assets, matching the sidebar counters and the risk composition card.
func (s *AssetStore) buildCompanyAssetSnapshotSummary(companyID int64) (CompanyAssetSnapshotSummary, error) {
	summary := emptyCompanyAssetSnapshotSummary()

	priority, err := s.PriorityBandCounts("", companyID, false)
	if err != nil {
		return summary, err
	}
	summary.Priority = priority

	externalCoverage, err := s.companyExternalCoverage(companyID)
	if err != nil {
		return summary, err
	}
	summary.Coverage.External = externalCoverage

	store := s.db.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if errors.Is(err, ErrAssetOwnerScopeNotFound) {
		summary.Planes = CompanyAssetSnapshotPlanes{External: externalCoverage.Total, Total: externalCoverage.Total}
		return summary, nil
	}
	if err != nil {
		return summary, err
	}

	intranetCoverage, err := s.companyPlaneCoverage(companyID, AssetPlaneIntranet)
	if err != nil {
		return summary, err
	}
	summary.Coverage.Intranet = intranetCoverage
	cloudCoverage, err := s.companyPlaneCoverage(companyID, AssetPlaneCloud)
	if err != nil {
		return summary, err
	}
	summary.Coverage.Cloud = cloudCoverage

	relations, err := store.relationStats(scope)
	if err != nil {
		return summary, err
	}
	if relations != nil {
		summary.Relations = relations
	}

	intranetGaps, err := store.TopGapItems(AssetPlaneIntranet, scope, companyAssetSnapshotMissingTopN)
	if err != nil {
		return summary, err
	}
	if intranetGaps != nil {
		summary.MissingTop.Intranet = intranetGaps
	}
	cloudGaps, err := store.TopGapItems(AssetPlaneCloud, scope, companyAssetSnapshotMissingTopN)
	if err != nil {
		return summary, err
	}
	if cloudGaps != nil {
		summary.MissingTop.Cloud = cloudGaps
	}

	summary.Planes = CompanyAssetSnapshotPlanes{
		External: externalCoverage.Total,
		Intranet: intranetCoverage.Total,
		Cloud:    cloudCoverage.Total,
	}
	summary.Planes.Total = summary.Planes.External + summary.Planes.Intranet + summary.Planes.Cloud
	return summary, nil
}

// CreateCompanyAssetSnapshot captures the current company asset picture and
// stores it as an immutable snapshot. The caller checks that the company
// exists.
func (s *AssetStore) CreateCompanyAssetSnapshot(companyID int64, createdBy, note string) (*CompanyAssetSnapshot, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("invalid company id")
	}
	createdBy = strings.TrimSpace(createdBy)
	if err := ValidateCompanyAssetSnapshotNote(note); err != nil {
		return nil, err
	}
	summary, err := s.buildCompanyAssetSnapshotSummary(companyID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return nil, err
	}
	out := &CompanyAssetSnapshot{
		CompanyID: companyID,
		CreatedBy: createdBy,
		Note:      note,
		Summary:   summary,
	}
	entities, err := s.snapshotEntityRows(context.Background(), companyID)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`
INSERT INTO company_asset_snapshots(company_id, created_by, note, summary_json)
VALUES ($1, $2, $3, $4::jsonb)
RETURNING id, created_at`, companyID, createdBy, note, string(raw)).Scan(&out.ID, &out.CreatedAt); err != nil {
		return nil, err
	}
	if err := insertCompanySnapshotEntities(context.Background(), tx, out.ID, companyID, entities); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListCompanyAssetSnapshots returns the newest snapshots of a company first.
func (s *AssetStore) ListCompanyAssetSnapshots(companyID int64, limit int) ([]CompanyAssetSnapshot, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("invalid company id")
	}
	if limit <= 0 {
		limit = companyAssetSnapshotDefaultLimit
	}
	if limit > companyAssetSnapshotMaxLimit {
		limit = companyAssetSnapshotMaxLimit
	}
	rows, err := s.db.Query(`
SELECT id, company_id, created_by, created_at, note, summary_json
FROM company_asset_snapshots
WHERE company_id = $1
ORDER BY created_at DESC, id DESC
LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompanyAssetSnapshot{}
	for rows.Next() {
		snap, err := scanCompanyAssetSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *snap)
	}
	return out, rows.Err()
}

// GetCompanyAssetSnapshot returns one snapshot of the company, or (nil, nil)
// when it does not exist (or belongs to another company).
func (s *AssetStore) GetCompanyAssetSnapshot(companyID, snapshotID int64) (*CompanyAssetSnapshot, error) {
	if companyID <= 0 || snapshotID <= 0 {
		return nil, fmt.Errorf("invalid snapshot id")
	}
	row := s.db.QueryRow(`
SELECT id, company_id, created_by, created_at, note, summary_json
FROM company_asset_snapshots
WHERE company_id = $1 AND id = $2`, companyID, snapshotID)
	snap, err := scanCompanyAssetSnapshot(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return snap, nil
}

type companyAssetSnapshotScanner interface {
	Scan(dest ...any) error
}

func scanCompanyAssetSnapshot(scanner companyAssetSnapshotScanner) (*CompanyAssetSnapshot, error) {
	var snap CompanyAssetSnapshot
	var raw []byte
	if err := scanner.Scan(&snap.ID, &snap.CompanyID, &snap.CreatedBy, &snap.CreatedAt, &snap.Note, &raw); err != nil {
		return nil, err
	}
	snap.Summary = emptyCompanyAssetSnapshotSummary()
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &snap.Summary); err != nil {
			return nil, fmt.Errorf("decode company asset snapshot summary: %w", err)
		}
	}
	if snap.Summary.Priority == nil {
		snap.Summary.Priority = &AssetPriorityBandCounts{}
	}
	if snap.Summary.Relations == nil {
		snap.Summary.Relations = []AssetPlaneRelationStat{}
	}
	if snap.Summary.MissingTop.Intranet == nil {
		snap.Summary.MissingTop.Intranet = []AssetPlaneGapItem{}
	}
	if snap.Summary.MissingTop.Cloud == nil {
		snap.Summary.MissingTop.Cloud = []AssetPlaneGapItem{}
	}
	return &snap, nil
}
