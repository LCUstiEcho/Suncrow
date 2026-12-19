package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ReassignExternalOwner explicitly assigns one external asset to a company.
// It updates assets.company_id with company_source='explicit' (so later
// attribution recompute never reverts it), moves the external adapter ref and
// every owned row through syncRefOwnerScopeTx, and records an audit row with
// action asset_owner_reassign. Callers own target validation and authorization.
func (s *AssetStore) ReassignExternalOwner(assetID, targetCompanyID, targetScopeID int64, actor, reason string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	var companyID *int64
	var companySource string
	if err := tx.QueryRow(`SELECT company_id, COALESCE(company_source,'') FROM assets WHERE id=$1 FOR UPDATE`, assetID).Scan(&companyID, &companySource); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrAssetNotFound
		}
		return 0, err
	}
	var refID, fromScope int64
	if err := tx.QueryRow(`SELECT id, owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1 FOR UPDATE`, assetID).Scan(&refID, &fromScope); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("external asset ref not found for asset %d", assetID)
		}
		return 0, err
	}
	if fromScope == targetScopeID && companyID != nil && *companyID == targetCompanyID && companySource == "explicit" {
		return 0, nil
	}
	if _, err := tx.Exec(`UPDATE assets SET company_id=$1, company_source='explicit', updated_at=now() WHERE id=$2`, targetCompanyID, assetID); err != nil {
		return 0, err
	}
	dropped, err := syncRefOwnerScopeTx(tx, []int64{refID}, targetScopeID)
	if err != nil {
		return 0, err
	}
	detail, err := json.Marshal(map[string]any{
		"asset_id":          assetID,
		"asset_ref_id":      refID,
		"before":            map[string]any{"company_id": companyID, "company_source": companySource, "owner_scope_id": fromScope},
		"after":             map[string]any{"company_id": targetCompanyID, "company_source": "explicit", "owner_scope_id": targetScopeID},
		"dropped_relations": dropped,
		"reason":            reason,
	})
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`
		INSERT INTO asset_scope_audit(entity_ref_id, action, from_owner_scope_id, to_owner_scope_id, actor, detail)
		VALUES ($1, 'asset_owner_reassign', $2, $3, $4, $5::jsonb)`,
		refID, fromScope, targetScopeID, actor, string(detail)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return dropped, nil
}
