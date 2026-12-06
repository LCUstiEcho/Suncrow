package db

import "fmt"

// AssetQualityReport is the compact "why are rows hidden" summary the assets
// page shows above the table.
type AssetQualityReport struct {
	Suspicious int            `json:"suspicious"`
	Reasons    map[string]int `json:"reasons"`
}

// QueryByQuality returns rows in one quality bucket for the review drawer. The
// caller supplies a validated bucket; only the two constants are recognised.
func (s *AssetStore) QueryByQuality(quality, typ string, limit, offset int, companyID, taskID int64) ([]*Asset, error) {
	if quality != AssetQualityOK && quality != AssetQualitySuspicious {
		return nil, fmt.Errorf("invalid asset quality %q", quality)
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{quality}
	q := assetSelectCols + " WHERE COALESCE(quality,'ok') = $1"
	if typ != "" {
		args = append(args, typ)
		q += fmt.Sprintf(" AND type = $%d", len(args))
	}
	if companyID > 0 {
		args = append(args, companyID)
		q += fmt.Sprintf(" AND company_id = $%d", len(args))
	}
	if taskID > 0 {
		args = append(args, taskID)
		q += fmt.Sprintf(" AND $%d = ANY(task_ids)", len(args))
	}
	q += pageClause(&args, limit, offset)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAssets(rows)
}

// CountByQuality counts one quality bucket for pagination.
func (s *AssetStore) CountByQuality(quality, typ string, companyID, taskID int64) (int, error) {
	if quality != AssetQualityOK && quality != AssetQualitySuspicious {
		return 0, fmt.Errorf("invalid asset quality %q", quality)
	}
	args := []any{quality}
	q := `SELECT count(*) FROM assets WHERE COALESCE(quality,'ok') = $1`
	if typ != "" {
		args = append(args, typ)
		q += fmt.Sprintf(" AND type = $%d", len(args))
	}
	if companyID > 0 {
		args = append(args, companyID)
		q += fmt.Sprintf(" AND company_id = $%d", len(args))
	}
	if taskID > 0 {
		args = append(args, taskID)
		q += fmt.Sprintf(" AND $%d = ANY(task_ids)", len(args))
	}
	var n int
	err := s.db.QueryRow(q, args...).Scan(&n)
	return n, err
}

// QualityReport returns the number of hidden rows and their reason buckets.
// A positive companyID narrows the report to that company so the banner and
// the review drawer agree with the company-filtered asset list.
func (s *AssetStore) QualityReport(companyID int64) (*AssetQualityReport, error) {
	args := []any{}
	where := "WHERE COALESCE(quality,'ok') = 'suspicious'"
	if companyID > 0 {
		args = append(args, companyID)
		where += " AND company_id = $1"
	}
	rows, err := s.db.Query(`
SELECT COALESCE(NULLIF(quality_reason,''),'unspecified'), COUNT(*)
FROM assets
`+where+`
GROUP BY 1
ORDER BY 2 DESC, 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	report := &AssetQualityReport{Reasons: map[string]int{}}
	for rows.Next() {
		var reason string
		var count int
		if err := rows.Scan(&reason, &count); err != nil {
			return nil, err
		}
		report.Reasons[reason] = count
		report.Suspicious += count
	}
	return report, rows.Err()
}
