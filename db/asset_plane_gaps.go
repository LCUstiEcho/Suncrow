package db

import "fmt"

// AssetPlaneGapItem is the minimal intranet/cloud projection behind the
// company "key assets" card. These planes carry no risk score, so the signal
// is how many identifying fields are still missing.
type AssetPlaneGapItem struct {
	RefID         int64    `json:"ref_id"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	MissingFields []string `json:"missing_fields"`
}

// TopGapItems returns up to limit in-scope intranet/cloud items that still
// have missing fields, ordered by the number of missing fields (desc), then
// most recently seen, then highest ref id. Items without gaps are excluded.
func (s *AssetPlaneStore) TopGapItems(plane string, owner AssetOwnerScope, limit int) ([]AssetPlaneGapItem, error) {
	if !validAssetPlane(plane) {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	union, err := s.itemUnion(plane)
	if err != nil {
		return nil, err
	}
	whereSQL, args, _ := buildItemFilterSQL(plane, AssetPlaneFilter{Plane: plane, Owner: owner}, nil)
	pageArgs := append([]any{}, args...)
	pageArgs = append(pageArgs, limit)
	rows, err := s.db.Query(fmt.Sprintf(`
		SELECT q.ref_id, q.kind, q.name, q.missing_json
		FROM (%s) q
		WHERE %s AND q.has_missing
		ORDER BY jsonb_array_length(q.missing_json::jsonb) DESC, q.last_seen DESC NULLS LAST, q.ref_id DESC
		LIMIT $%d`, union, whereSQL, len(args)+1), pageArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetPlaneGapItem{}
	for rows.Next() {
		var item AssetPlaneGapItem
		var missingJSON string
		if err := rows.Scan(&item.RefID, &item.Kind, &item.Name, &missingJSON); err != nil {
			return nil, err
		}
		item.MissingFields = decodeJSONStringArray(missingJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}
