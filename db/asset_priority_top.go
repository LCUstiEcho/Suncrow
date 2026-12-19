package db

// TopPriorityAssets returns the highest-rated external assets of one company
// using the same best-entry order as the priority sort: score first, NULL
// scores last, stale only demotes ties. Only assets that have a stored entry
// score are returned, so unscored assets never appear as "key" assets;
// insufficient_data rows (stored score, no numeric value) are kept and sort
// after numeric scores. The returned rows carry their Priority summary.
func (s *AssetStore) TopPriorityAssets(companyID int64, limit int) ([]*Asset, error) {
	if s == nil || s.db == nil || companyID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	sort := AssetSort{Field: AssetSortPriority, Desc: true}
	scored := true
	filter := AssetListFilter{Scored: &scored}
	args := []any{companyID}
	where := filter.appendWhere("company_id = $1 AND COALESCE(quality,'ok') = 'ok'", &args)
	q := assetSelectCols + assetPriorityJoin(sort, filter) + " WHERE " + where + pageClauseSorted(&args, limit, 0, sort)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	assets, err := scanAssets(rows)
	if err != nil {
		return nil, err
	}
	if err := s.AttachAssetPriorities(assets); err != nil {
		return nil, err
	}
	return assets, nil
}
