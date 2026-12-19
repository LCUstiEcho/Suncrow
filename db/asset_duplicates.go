package db

import "context"

// DuplicateAssetGroup is one canonical-key collision. Before the canonical
// migration these are legacy rows; after it the list is expected to be empty,
// but the API keeps the dry-run view for manual imports that bypass triggers.
type DuplicateAssetGroup struct {
	CanonicalKey string   `json:"canonical_key"`
	Type         string   `json:"type"`
	AssetIDs     []int64  `json:"asset_ids"`
	Labels       []string `json:"labels"`
	Count        int      `json:"count"`
}

// DuplicateAssetGroups lists canonical-key collisions, newest groups first.
func (s *AssetStore) DuplicateAssetGroups(ctx context.Context, limit int) ([]DuplicateAssetGroup, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT canonical_key, min(type), array_agg(id ORDER BY id), count(*)
FROM assets
WHERE COALESCE(canonical_key,'') <> ''
  AND NOT `+assetArchivedPredicateSQL("assets")+`
GROUP BY canonical_key
HAVING count(*) > 1
ORDER BY count(*) DESC, canonical_key
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DuplicateAssetGroup{}
	for rows.Next() {
		var g DuplicateAssetGroup
		if err := rows.Scan(&g.CanonicalKey, &g.Type, &g.AssetIDs, &g.Count); err != nil {
			return nil, err
		}
		labels, err := s.assetLabelsByID(ctx, g.AssetIDs)
		if err != nil {
			return nil, err
		}
		g.Labels = labels
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *AssetStore) assetLabelsByID(ctx context.Context, ids []int64) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, COALESCE(NULLIF(url,''), NULLIF(domain,''), NULLIF(app_name,''),
                    NULLIF(ip,''), NULLIF(bundle_id,''), '#'||id::text)
FROM assets WHERE id = ANY($1::bigint[])
ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0, len(ids))
	for rows.Next() {
		var id int64
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, err
		}
		out = append(out, label)
	}
	return out, rows.Err()
}

// MergeDuplicateAssets runs the same consolidation used by migration 0057.
// It is idempotent and returns the number of removed rows.
func (s *AssetStore) MergeDuplicateAssets(ctx context.Context) (int64, error) {
	var merged int64
	err := s.db.QueryRowContext(ctx, `SELECT suncrow_merge_duplicate_assets()`).Scan(&merged)
	return merged, err
}
