package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	ErrAppTargetInvalid = errors.New("invalid app network target")
	ErrAppTargetMissing = errors.New("app network target not found")
	ErrAppAssetMissing  = errors.New("app asset not found")
)

// AppNetworkTarget links a store app asset to the network surface that serves
// it. It is a mapping, not an authorization: job scope still has to be covered
// by the company/task rules.
type AppNetworkTarget struct {
	ID         int64     `json:"id"`
	AppAssetID int64     `json:"app_asset_id"`
	CompanyID  int64     `json:"company_id,omitempty"`
	TargetType string    `json:"target_type"`
	Value      string    `json:"value"`
	Source     string    `json:"source"`
	SourceRef  string    `json:"source_ref,omitempty"`
	CreatedBy  string    `json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// AppNetworkTargetInput is the operator/connector payload for one mapping.
type AppNetworkTargetInput struct {
	TargetType string `json:"target_type"`
	Value      string `json:"value"`
	Source     string `json:"source"`
	SourceRef  string `json:"source_ref"`
}

func normalizeAppTargetType(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "root_domain", "domain":
		return "root_domain", nil
	case "subdomain":
		return "subdomain", nil
	case "ip":
		return "ip", nil
	case "cidr":
		return "cidr", nil
	case "url", "http_url", "service":
		return "url", nil
	}
	return "", fmt.Errorf("%w: target_type must be root_domain/subdomain/ip/cidr/url", ErrAppTargetInvalid)
}

func normalizeAppTarget(in AppNetworkTargetInput) (AppNetworkTargetInput, error) {
	kind, err := normalizeAppTargetType(in.TargetType)
	if err != nil {
		return in, err
	}
	value, err := scan.NormalizeScopeTarget(kind, in.Value)
	if err != nil {
		return in, fmt.Errorf("%w: %v", ErrAppTargetInvalid, err)
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "manual"
	}
	if len(source) > 64 || len(in.SourceRef) > 512 {
		return in, fmt.Errorf("%w: source/source_ref is too long", ErrAppTargetInvalid)
	}
	return AppNetworkTargetInput{
		TargetType: kind,
		Value:      value,
		Source:     source,
		SourceRef:  strings.TrimSpace(in.SourceRef),
	}, nil
}

func (s *ScanStore) ListAppNetworkTargets(appID int64) ([]AppNetworkTarget, error) {
	if appID <= 0 {
		return nil, fmt.Errorf("%w: app asset id must be positive", ErrAppAssetMissing)
	}
	if err := s.requireAppAsset(appID); err != nil {
		return nil, err
	}
	return s.listAppNetworkTargetsWhere(`app_asset_id=$1`, appID)
}

func (s *ScanStore) listAppNetworkTargetsWhere(where string, args ...any) ([]AppNetworkTarget, error) {
	rows, err := s.db.Query(`
SELECT id, app_asset_id, COALESCE(company_id,0), target_type, value,
       source, source_ref, created_by, created_at, updated_at
FROM app_network_targets
WHERE `+where+`
ORDER BY target_type, value`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppNetworkTarget{}
	for rows.Next() {
		var t AppNetworkTarget
		if err := rows.Scan(&t.ID, &t.AppAssetID, &t.CompanyID, &t.TargetType, &t.Value,
			&t.Source, &t.SourceRef, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *ScanStore) requireAppAsset(appID int64) error {
	var assetType string
	var companyID sql.NullInt64
	err := s.db.QueryRow(`SELECT type, company_id FROM assets WHERE id=$1`, appID).
		Scan(&assetType, &companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAppAssetMissing
	}
	if err != nil {
		return err
	}
	if assetType != "app" {
		return fmt.Errorf("%w: asset %d is %s, not app", ErrAppAssetMissing, appID, assetType)
	}
	return nil
}

// UpsertAppNetworkTargets adds/replaces mappings for one app. Re-importing the
// same connector run updates provenance instead of creating duplicate rows.
func (s *ScanStore) UpsertAppNetworkTargets(appID int64, createdBy string, inputs []AppNetworkTargetInput) ([]AppNetworkTarget, error) {
	if appID <= 0 {
		return nil, fmt.Errorf("%w: app asset id must be positive", ErrAppAssetMissing)
	}
	if len(inputs) == 0 {
		return nil, fmt.Errorf("%w: at least one target is required", ErrAppTargetInvalid)
	}
	if len(inputs) > 200 {
		return nil, fmt.Errorf("%w: at most 200 targets are accepted at once", ErrAppTargetInvalid)
	}
	var companyID sql.NullInt64
	var assetType string
	if err := s.db.QueryRow(`SELECT type, company_id FROM assets WHERE id=$1`, appID).
		Scan(&assetType, &companyID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAppAssetMissing
		}
		return nil, err
	}
	if assetType != "app" {
		return nil, fmt.Errorf("%w: asset %d is %s, not app", ErrAppAssetMissing, appID, assetType)
	}
	normalized := make([]AppNetworkTargetInput, 0, len(inputs))
	seen := map[string]bool{}
	for _, in := range inputs {
		n, err := normalizeAppTarget(in)
		if err != nil {
			return nil, err
		}
		key := n.TargetType + "\x00" + n.Value
		if seen[key] {
			continue
		}
		seen[key] = true
		normalized = append(normalized, n)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, in := range normalized {
		if _, err := tx.Exec(`
INSERT INTO app_network_targets(app_asset_id, company_id, target_type, value, source, source_ref, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (app_asset_id, target_type, value) DO UPDATE
SET source=EXCLUDED.source, source_ref=EXCLUDED.source_ref, updated_at=now()`,
			appID, companyID, in.TargetType, in.Value, in.Source, in.SourceRef,
			strings.TrimSpace(createdBy)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ListAppNetworkTargets(appID)
}

func (s *ScanStore) DeleteAppNetworkTarget(appID, targetID int64) error {
	if appID <= 0 || targetID <= 0 {
		return ErrAppTargetMissing
	}
	res, err := s.db.Exec(`DELETE FROM app_network_targets WHERE id=$1 AND app_asset_id=$2`, targetID, appID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrAppTargetMissing
	}
	return nil
}

// ResolveAppNetworkTargets returns mappings for the given app asset ids. Scope
// expansion uses it after selecting app rows so the mapping query stays bounded.
func (s *ScanStore) ResolveAppNetworkTargets(appIDs []int64) (map[int64][]AppNetworkTarget, error) {
	out := map[int64][]AppNetworkTarget{}
	if len(appIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT id, app_asset_id, COALESCE(company_id,0), target_type, value,
       source, source_ref, created_by, created_at, updated_at
FROM app_network_targets
WHERE app_asset_id = ANY($1::bigint[])
ORDER BY app_asset_id, target_type, value`, int64Array(appIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t AppNetworkTarget
		if err := rows.Scan(&t.ID, &t.AppAssetID, &t.CompanyID, &t.TargetType, &t.Value,
			&t.Source, &t.SourceRef, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out[t.AppAssetID] = append(out[t.AppAssetID], t)
	}
	return out, rows.Err()
}
