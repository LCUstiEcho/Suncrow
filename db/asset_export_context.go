package db

import "context"

// AttachExportOwnership fills company and owner-scope context for an export
// page. The lookups are batched by page so callers never issue one query per
// asset.
func (s *AssetStore) AttachExportOwnership(ctx context.Context, assets []*Asset) error {
	if s == nil || s.db == nil || len(assets) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(assets))
	companyIDs := make([]int64, 0, len(assets))
	byID := make(map[int64]*Asset, len(assets))
	seenCompany := map[int64]bool{}
	for _, asset := range assets {
		if asset == nil || asset.ID <= 0 {
			continue
		}
		ids = append(ids, asset.ID)
		byID[asset.ID] = asset
		if asset.CompanyID != nil && !seenCompany[*asset.CompanyID] {
			seenCompany[*asset.CompanyID] = true
			companyIDs = append(companyIDs, *asset.CompanyID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	companyNames := map[int64]string{}
	if len(companyIDs) > 0 {
		rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM companies WHERE id = ANY($1::bigint[])`, companyIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			companyNames[id] = name
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	type ownership struct {
		scopeID   int64
		kind      string
		companyID *int64
	}
	ownerships := map[int64]ownership{}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT ON (ar.local_id) ar.local_id, ar.owner_scope_id, os.kind, os.company_id
FROM asset_refs ar
JOIN asset_owner_scopes os ON os.id=ar.owner_scope_id
WHERE ar.plane='external' AND ar.local_id = ANY($1::bigint[])
ORDER BY ar.local_id, ar.id DESC`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var assetID int64
		var item ownership
		if err := rows.Scan(&assetID, &item.scopeID, &item.kind, &item.companyID); err != nil {
			rows.Close()
			return err
		}
		ownerships[assetID] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, asset := range assets {
		if asset == nil {
			continue
		}
		if own, ok := ownerships[asset.ID]; ok {
			id := own.scopeID
			asset.OwnerScopeID = &id
			asset.OwnerScopeKind = own.kind
			if asset.CompanyID == nil && own.companyID != nil {
				value := *own.companyID
				asset.CompanyID = &value
			}
		}
		if asset.CompanyID == nil {
			asset.CompanyName = ""
			asset.Unassigned = true
			if asset.OwnerScopeKind == "" {
				asset.OwnerScopeKind = "unassigned"
			}
			continue
		}
		asset.CompanyName = companyNames[*asset.CompanyID]
		if asset.OwnerScopeKind == "" {
			asset.OwnerScopeKind = "company"
		}
	}
	return nil
}
