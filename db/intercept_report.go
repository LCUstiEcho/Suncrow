package db

import (
	"fmt"
	"sort"
)

// InterceptReport is the operator-facing guardrail health summary used by
// GET /api/intercept/report. It exposes queue pressure and feedback coverage
// without copying command text into the report.
type InterceptReport struct {
	Days                    int                    `json:"days"`
	NoisyRules              int                    `json:"noisy_rules"`
	TopNoisy                []InterceptRuleInsight `json:"top_noisy"`
	PendingTotal            int                    `json:"pending_total"`
	PendingOldestAgeSeconds int64                  `json:"pending_oldest_age_seconds"`
	PendingHighRisk         int                    `json:"pending_high_risk"`
	RepeatApprovals         int                    `json:"repeat_approvals"`
	LimitEvents             int                    `json:"limit_events"`
	RegressionSamples       int                    `json:"regression_samples"`
	RegressionByLabel       map[string]int         `json:"regression_by_label"`
}

// GetInterceptReport summarizes rule noise, pending SLA, queue protections and
// regression sample coverage for the last days (1-90).
func (d *DB) GetInterceptReport(days int) (InterceptReport, error) {
	if days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	out := InterceptReport{
		Days:              days,
		TopNoisy:          []InterceptRuleInsight{},
		RegressionByLabel: map[string]int{},
	}
	insights, err := d.GetInterceptInsights(days)
	if err != nil {
		return out, err
	}
	out.NoisyRules = insights.NoisyRules
	for _, rule := range insights.Rules {
		if rule.Recommendation == "noisy" {
			out.TopNoisy = append(out.TopNoisy, rule)
		}
	}
	sort.SliceStable(out.TopNoisy, func(i, j int) bool {
		if out.TopNoisy[i].Hits == out.TopNoisy[j].Hits {
			return out.TopNoisy[i].ApprovalRate != nil && out.TopNoisy[j].ApprovalRate != nil &&
				*out.TopNoisy[i].ApprovalRate > *out.TopNoisy[j].ApprovalRate
		}
		return out.TopNoisy[i].Hits > out.TopNoisy[j].Hits
	})
	if len(out.TopNoisy) > 5 {
		out.TopNoisy = out.TopNoisy[:5]
	}

	if err := d.QueryRow(`
SELECT
  COUNT(*),
  COALESCE(MAX(EXTRACT(EPOCH FROM (NOW() - p.created_at))), 0)::bigint,
  COUNT(*) FILTER (WHERE COALESCE(r.risk_level, '') IN ('high', 'critical'))
FROM intercept_pending p
LEFT JOIN intercept_rules r ON r.id = p.rule_id
WHERE p.status = 'pending'`).Scan(
		&out.PendingTotal, &out.PendingOldestAgeSeconds, &out.PendingHighRisk); err != nil {
		return out, fmt.Errorf("intercept report pending: %w", err)
	}
	if err := d.QueryRow(`
SELECT COUNT(*) FROM intercept_pending
WHERE decision_source = 'repeat'
  AND created_at >= NOW() - make_interval(days => $1::int)`, days).Scan(&out.RepeatApprovals); err != nil {
		return out, fmt.Errorf("intercept report repeat: %w", err)
	}
	if err := d.QueryRow(`
SELECT COUNT(*) FROM guardrail_limit_events
WHERE created_at >= NOW() - make_interval(days => $1::int)`, days).Scan(&out.LimitEvents); err != nil {
		return out, fmt.Errorf("intercept report limits: %w", err)
	}
	rows, err := d.Query(`
SELECT label, COUNT(*) FROM intercept_regression_samples
WHERE created_at >= NOW() - make_interval(days => $1::int)
GROUP BY label`, days)
	if err != nil {
		return out, fmt.Errorf("intercept report samples: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var label string
		var count int
		if err := rows.Scan(&label, &count); err != nil {
			return out, err
		}
		out.RegressionByLabel[label] = count
		out.RegressionSamples += count
	}
	return out, rows.Err()
}
