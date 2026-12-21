package db

import "time"

// InterceptRevisionInsight summarizes decisions recorded under one policy
// revision. Rows predating versioning are grouped under revision 0.
type InterceptRevisionInsight struct {
	PolicyRevision int64     `json:"policy_revision"`
	Hits           int64     `json:"hits"`
	Allowed        int64     `json:"allowed"`
	Denied         int64     `json:"denied"`
	Timeout        int64     `json:"timeout"`
	Pending        int64     `json:"pending"`
	Repeat         int64     `json:"repeat"`
	FirstAt        time.Time `json:"first_at"`
	LastAt         time.Time `json:"last_at"`
}

// GetInterceptRevisionInsights groups the last days of approval records by
// policy_revision so before/after comparisons never mix rule versions.
func (d *DB) GetInterceptRevisionInsights(days int) ([]InterceptRevisionInsight, error) {
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	rows, err := d.Query(`
SELECT COALESCE(p.policy_revision, 0) AS revision,
       COUNT(*) AS hits,
       COUNT(*) FILTER (WHERE p.status='allowed') AS allowed,
       COUNT(*) FILTER (WHERE p.status='denied') AS denied,
       COUNT(*) FILTER (WHERE p.status='timeout') AS timeout,
       COUNT(*) FILTER (WHERE p.status='pending') AS pending,
       COUNT(*) FILTER (WHERE p.decision_source='repeat') AS repeat,
       MIN(p.created_at), MAX(p.created_at)
  FROM intercept_pending p
 WHERE p.created_at >= NOW() - make_interval(days => $1)
 GROUP BY 1
 ORDER BY 1 DESC`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InterceptRevisionInsight{}
	for rows.Next() {
		var v InterceptRevisionInsight
		if err := rows.Scan(&v.PolicyRevision, &v.Hits, &v.Allowed, &v.Denied, &v.Timeout, &v.Pending, &v.Repeat, &v.FirstAt, &v.LastAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
