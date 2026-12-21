package db

import (
	"fmt"
	"math"
	"time"
)

// InterceptRuleInsight summarizes how often one ask rule prompted a human and
// how those prompts were resolved over the selected window. Prompts decided by
// a rule or the model fallback are excluded: this measures manual approval
// noise, not automatic rule evaluations.
type InterceptRuleInsight struct {
	RuleID         int64      `json:"rule_id"`
	Name           string     `json:"name"`
	Action         string     `json:"action"`
	Enabled        bool       `json:"enabled"`
	Priority       int        `json:"priority"`
	RiskLevel      string     `json:"risk_level"`
	Hits           int        `json:"hits"`
	Allowed        int        `json:"allowed"`
	Denied         int        `json:"denied"`
	Timeout        int        `json:"timeout"`
	Pending        int        `json:"pending"`
	ApprovalRate   *float64   `json:"approval_rate,omitempty"`
	LastHit        *time.Time `json:"last_hit,omitempty"`
	Recommendation string     `json:"recommendation"`
	Samples        []string   `json:"samples,omitempty"`
}

// InterceptInsights is the aggregate response of GET /api/intercept/insights.
type InterceptInsights struct {
	Days         int                    `json:"days"`
	AskRules     int                    `json:"ask_rules"`
	Hits         int                    `json:"hits"`
	Allowed      int                    `json:"allowed"`
	Denied       int                    `json:"denied"`
	Timeout      int                    `json:"timeout"`
	Pending      int                    `json:"pending"`
	ApprovalRate *float64               `json:"approval_rate,omitempty"`
	NoisyRules   int                    `json:"noisy_rules"`
	Rules        []InterceptRuleInsight `json:"rules"`
}

// ClassifyInterceptInsight turns the raw counts into a conservative tuning
// hint. It is only advice: callers never apply it to a rule automatically.
func ClassifyInterceptInsight(ins InterceptRuleInsight) string {
	if ins.Hits == 0 {
		return "idle"
	}
	decided := ins.Allowed + ins.Denied + ins.Timeout
	if decided >= 5 && ins.ApprovalRate != nil && *ins.ApprovalRate >= 80 {
		return "noisy"
	}
	if decided >= 3 && ins.ApprovalRate != nil && *ins.ApprovalRate <= 20 {
		return "strict"
	}
	return "active"
}

// GetInterceptInsights computes per-rule approval statistics for the last
// days (1-90). Unknown rule levels fall back to medium, matching the rest of
// the intercept API.
func (d *DB) GetInterceptInsights(days int) (InterceptInsights, error) {
	if days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	out := InterceptInsights{Days: days, Rules: []InterceptRuleInsight{}}
	rows, err := d.Query(`
WITH period AS (
    SELECT now() - make_interval(days => $1::int) AS since
),
prompts AS (
    SELECT p.*
    FROM intercept_pending p
    WHERE p.created_at >= (SELECT since FROM period)
      AND p.rule_id IS NOT NULL
      AND COALESCE(p.decided_by, '') NOT IN ('rule', 'model')
),
stats AS (
    SELECT r.id,
           r.name,
           r.action,
           r.enabled,
           r.priority,
           r.risk_level,
           count(p.id) AS hits,
           count(p.id) FILTER (WHERE p.status = 'allowed') AS allowed,
           count(p.id) FILTER (WHERE p.status = 'denied') AS denied,
           count(p.id) FILTER (WHERE p.status = 'timeout') AS timeout,
           count(p.id) FILTER (WHERE p.status = 'pending') AS pending,
           max(p.created_at) AS last_hit
    FROM intercept_rules r
    LEFT JOIN prompts p ON p.rule_id = r.id
    WHERE r.action = 'ask'
    GROUP BY r.id, r.name, r.action, r.enabled, r.priority, r.risk_level
)
SELECT id, name, action, enabled, priority, risk_level,
       hits, allowed, denied, timeout, pending, last_hit
FROM stats
ORDER BY hits DESC, priority DESC, id`, days)
	if err != nil {
		return out, fmt.Errorf("intercept insights: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r InterceptRuleInsight
		if err := rows.Scan(&r.RuleID, &r.Name, &r.Action, &r.Enabled, &r.Priority, &r.RiskLevel,
			&r.Hits, &r.Allowed, &r.Denied, &r.Timeout, &r.Pending, &r.LastHit); err != nil {
			return out, err
		}
		if r.RiskLevel == "" {
			r.RiskLevel = "medium"
		}
		decided := r.Allowed + r.Denied + r.Timeout
		if decided > 0 {
			rate := math.Round(1000*float64(r.Allowed)/float64(decided)) / 10
			r.ApprovalRate = &rate
		}
		r.Recommendation = ClassifyInterceptInsight(r)
		out.Rules = append(out.Rules, r)
		if r.Recommendation == "noisy" {
			out.NoisyRules++
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	samples, err := d.interceptInsightSamples(days)
	if err != nil {
		return out, err
	}
	for i := range out.Rules {
		out.Rules[i].Samples = samples[out.Rules[i].RuleID]
		if out.Rules[i].Samples == nil {
			out.Rules[i].Samples = []string{}
		}
		out.AskRules++
		out.Hits += out.Rules[i].Hits
		out.Allowed += out.Rules[i].Allowed
		out.Denied += out.Rules[i].Denied
		out.Timeout += out.Rules[i].Timeout
		out.Pending += out.Rules[i].Pending
	}
	decided := out.Allowed + out.Denied + out.Timeout
	if decided > 0 {
		rate := math.Round(1000*float64(out.Allowed)/float64(decided)) / 10
		out.ApprovalRate = &rate
	}
	return out, nil
}

// interceptInsightSamples returns up to three recent request previews per rule
// so the optimizer UI can show what actually triggered a noisy rule.
func (d *DB) interceptInsightSamples(days int) (map[int64][]string, error) {
	rows, err := d.Query(`
WITH period AS (
    SELECT now() - make_interval(days => $1::int) AS since
),
ranked AS (
    SELECT p.rule_id,
           left(regexp_replace(p.tool_input::text, '[[:space:]]+', ' ', 'g'), 240) AS sample,
           row_number() OVER (PARTITION BY p.rule_id ORDER BY p.created_at DESC) AS rn
    FROM intercept_pending p
    WHERE p.created_at >= (SELECT since FROM period)
      AND p.rule_id IS NOT NULL
      AND COALESCE(p.decided_by, '') NOT IN ('rule', 'model')
)
SELECT rule_id, sample
FROM ranked
WHERE rn <= 3
ORDER BY rule_id, rn`, days)
	if err != nil {
		return nil, fmt.Errorf("intercept insight samples: %w", err)
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var sample string
		if err := rows.Scan(&id, &sample); err != nil {
			return nil, err
		}
		out[id] = append(out[id], sample)
	}
	return out, rows.Err()
}
