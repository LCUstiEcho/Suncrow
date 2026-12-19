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
	return s.QueryByQualitySorted(quality, typ, limit, offset, companyID, taskID, DefaultAssetSort())
}

// QueryByQualitySorted is QueryByQuality with a validated sort order and
// optional orthogonal filter.
func (s *AssetStore) QueryByQualitySorted(quality, typ string, limit, offset int, companyID, taskID int64, sort AssetSort, filters ...AssetListFilter) ([]*Asset, error) {
	filter := firstAssetListFilter(filters)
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
	where := "COALESCE(quality,'ok') = $1"
	if typ != "" {
		args = append(args, typ)
		where += fmt.Sprintf(" AND type = $%d", len(args))
	}
	if companyID > 0 {
		args = append(args, companyID)
		where += fmt.Sprintf(" AND company_id = $%d", len(args))
	}
	if taskID > 0 {
		args = append(args, taskID)
		where += fmt.Sprintf(" AND $%d = ANY(task_ids)", len(args))
	}
	where = filter.appendWhere(where, &args)
	q := assetSelectCols + assetPriorityJoin(sort, filter) + " WHERE " + where + pageClauseSorted(&args, limit, offset, sort)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAssets(rows)
}

// CountByQuality counts one quality bucket for pagination.
func (s *AssetStore) CountByQuality(quality, typ string, companyID, taskID int64, filters ...AssetListFilter) (int, error) {
	filter := firstAssetListFilter(filters)
	if quality != AssetQualityOK && quality != AssetQualitySuspicious {
		return 0, fmt.Errorf("invalid asset quality %q", quality)
	}
	args := []any{quality}
	where := "COALESCE(quality,'ok') = $1"
	if typ != "" {
		args = append(args, typ)
		where += fmt.Sprintf(" AND type = $%d", len(args))
	}
	if companyID > 0 {
		args = append(args, companyID)
		where += fmt.Sprintf(" AND company_id = $%d", len(args))
	}
	if taskID > 0 {
		args = append(args, taskID)
		where += fmt.Sprintf(" AND $%d = ANY(task_ids)", len(args))
	}
	where = filter.appendWhere(where, &args)
	var n int
	err := s.db.QueryRow("SELECT count(*) FROM assets"+assetPriorityJoin(AssetSort{}, filter)+" WHERE "+where, args...).Scan(&n)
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

// ReviewQuality applies an operator review decision to a bounded batch of
// assets. "ok" restores a suspicious row to the visible list and clears the
// reason; "suspicious" hides a row manually. The two buckets are the only
// accepted targets so a typo can never write an unknown quality value.
func (s *AssetStore) ReviewQuality(ids []int64, quality string) (int64, error) {
	if quality != AssetQualityOK && quality != AssetQualitySuspicious {
		return 0, fmt.Errorf("invalid asset quality %q", quality)
	}
	unique := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return 0, fmt.Errorf("no asset ids")
	}
	if len(unique) > 1000 {
		return 0, fmt.Errorf("too many asset ids (max 1000)")
	}
	reason := ""
	if quality == AssetQualitySuspicious {
		reason = "manual"
	}
	res, err := s.db.Exec(`
UPDATE assets
SET quality = $2, quality_reason = $3, updated_at = now()
WHERE id = ANY($1::bigint[])`, int64Array(unique), quality, reason)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
