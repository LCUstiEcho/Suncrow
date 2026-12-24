package db

// AssetPriorityBandBreakdown counts external assets per rating band. Every
// number is per asset (its highest entry score), matching the priority
// summary attached to list rows. Unscored assets have no stored score row at
// all and stay apart from insufficient_data, which has a row but no numeric
// score.
type AssetPriorityBandBreakdown struct {
	Critical         int `json:"critical"`
	High             int `json:"high"`
	Normal           int `json:"normal"`
	Low              int `json:"low"`
	InsufficientData int `json:"insufficient_data"`
	Unscored         int `json:"unscored"`
}

// AssetPriorityBandCounts is the rating distribution for one asset list
// scope (type / company / unassigned, quality = ok).
type AssetPriorityBandCounts struct {
	Total  int                        `json:"total"`
	Scored int                        `json:"scored"`
	Bands  AssetPriorityBandBreakdown `json:"bands"`
}

// PriorityBandCounts aggregates the same scope as the external asset list and
// reuses the best-entry LATERAL that priority sorting and filtering rely on,
// so the sidebar numbers always reconcile with the list totals.
func (s *AssetStore) PriorityBandCounts(typ string, companyID int64, unassigned bool) (*AssetPriorityBandCounts, error) {
	query := `SELECT count(*),
       count(pri.score_id),
       count(*) FILTER (WHERE pri.score_id IS NOT NULL AND pri.effective_band = 'critical'),
       count(*) FILTER (WHERE pri.score_id IS NOT NULL AND pri.effective_band = 'high'),
       count(*) FILTER (WHERE pri.score_id IS NOT NULL AND pri.effective_band = 'normal'),
       count(*) FILTER (WHERE pri.score_id IS NOT NULL AND pri.effective_band = 'low'),
       count(*) FILTER (WHERE pri.score_id IS NOT NULL AND pri.effective_band = 'insufficient_data'),
       count(*) FILTER (WHERE pri.score_id IS NULL)
FROM assets` + assetPriorityLateralSQL + `
WHERE COALESCE(quality, 'ok') = 'ok'
  AND NOT ` + assetArchivedPredicateSQL("assets") + `
  AND ($1 = '' OR type = $1)
  AND ($2 = 0 OR company_id = $2)
  AND (NOT $3::boolean OR company_id IS NULL)`
	out := &AssetPriorityBandCounts{}
	if err := s.db.QueryRow(query, typ, companyID, unassigned).Scan(
		&out.Total, &out.Scored,
		&out.Bands.Critical, &out.Bands.High, &out.Bands.Normal, &out.Bands.Low,
		&out.Bands.InsufficientData, &out.Bands.Unscored,
	); err != nil {
		return nil, err
	}
	return out, nil
}
