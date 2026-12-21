package db

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// InterceptRuleInsight summarizes how often one ask rule prompted a human and
// how those prompts were resolved over the selected window. Prompts decided by
// a rule or the model fallback are excluded: this measures manual approval
// noise, not automatic rule evaluations.
type InterceptRuleInsight struct {
	RuleID         int64                  `json:"rule_id"`
	Name           string                 `json:"name"`
	Action         string                 `json:"action"`
	Enabled        bool                   `json:"enabled"`
	Priority       int                    `json:"priority"`
	RiskLevel      string                 `json:"risk_level"`
	Hits           int                    `json:"hits"`
	Allowed        int                    `json:"allowed"`
	Denied         int                    `json:"denied"`
	Timeout        int                    `json:"timeout"`
	Pending        int                    `json:"pending"`
	ApprovalRate   *float64               `json:"approval_rate,omitempty"`
	LastHit        *time.Time             `json:"last_hit,omitempty"`
	Recommendation string                 `json:"recommendation"`
	Samples        []string               `json:"samples,omitempty"`
	SampleGroups   []InterceptSampleGroup `json:"sample_groups,omitempty"`
}

// InterceptSampleGroup is one normalized request signature and how many times
// it triggered a rule in the selected window.
type InterceptSampleGroup struct {
	Signature string `json:"signature"`
	Sample    string `json:"sample"`
	Count     int    `json:"count"`
	PendingID int64  `json:"pending_id,omitempty"`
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
      AND COALESCE(p.decision_source, '') <> 'repeat'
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
	groups, err := d.interceptInsightSampleGroups(days)
	if err != nil {
		return out, err
	}
	for i := range out.Rules {
		out.Rules[i].Samples = samples[out.Rules[i].RuleID]
		if out.Rules[i].Samples == nil {
			out.Rules[i].Samples = []string{}
		}
		out.Rules[i].SampleGroups = groups[out.Rules[i].RuleID]
		if out.Rules[i].SampleGroups == nil {
			out.Rules[i].SampleGroups = []InterceptSampleGroup{}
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
      AND COALESCE(p.decision_source, '') <> 'repeat'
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

// interceptInsightSampleGroups clusters prompt inputs by normalized text and
// returns the three most frequent signatures per rule. It distinguishes one
// repeated command from many different commands hitting an over-broad rule.
func (d *DB) interceptInsightSampleGroups(days int) (map[int64][]InterceptSampleGroup, error) {
	rows, err := d.Query(`
WITH period AS (
    SELECT now() - make_interval(days => $1::int) AS since
),
normalized AS (
    SELECT p.rule_id,
           p.id,
           md5(regexp_replace(p.tool_input::text, '[[:space:]]+', ' ', 'g')) AS sig,
           left(regexp_replace(p.tool_input::text, '[[:space:]]+', ' ', 'g'), 240) AS sample,
           p.created_at
    FROM intercept_pending p
    WHERE p.created_at >= (SELECT since FROM period)
      AND p.rule_id IS NOT NULL
      AND COALESCE(p.decided_by, '') NOT IN ('rule', 'model')
      AND COALESCE(p.decision_source, '') <> 'repeat'
),
grouped AS (
    SELECT rule_id, sig, min(sample) AS sample, count(*) AS n, max(created_at) AS last_seen,
           (array_agg(id ORDER BY created_at DESC))[1] AS pending_id
    FROM normalized
    GROUP BY rule_id, sig
),
ranked AS (
    SELECT rule_id, sig, sample, n, pending_id,
           row_number() OVER (PARTITION BY rule_id ORDER BY n DESC, last_seen DESC, sig) AS rn
    FROM grouped
)
SELECT rule_id, sig, sample, n, pending_id
FROM ranked
WHERE rn <= 3
ORDER BY rule_id, rn`, days)
	if err != nil {
		return nil, fmt.Errorf("intercept insight sample groups: %w", err)
	}
	defer rows.Close()
	out := map[int64][]InterceptSampleGroup{}
	for rows.Next() {
		var id int64
		var g InterceptSampleGroup
		if err := rows.Scan(&id, &g.Signature, &g.Sample, &g.Count, &g.PendingID); err != nil {
			return nil, err
		}
		out[id] = append(out[id], g)
	}
	return out, rows.Err()
}

// InterceptPromptSample is one recent raw request that triggered a rule.
type InterceptPromptSample struct {
	PendingID int64           `json:"pending_id"`
	ToolName  string          `json:"tool_name"`
	Input     json.RawMessage `json:"input"`
}

// ListInterceptPromptSamples returns recent human-approval prompts for a rule
// so the tuning preview can test a candidate pattern against real inputs.
func (d *DB) ListInterceptPromptSamples(ruleID int64, days, limit int) ([]InterceptPromptSample, error) {
	if days < 1 {
		days = 30
	}
	if days > 90 {
		days = 90
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := d.Query(`
SELECT p.id, p.tool_name, p.tool_input
FROM intercept_pending p
WHERE p.rule_id = $1
  AND p.created_at >= now() - make_interval(days => $2::int)
  AND COALESCE(p.decided_by, '') NOT IN ('rule', 'model')
  AND COALESCE(p.decision_source, '') <> 'repeat'
ORDER BY p.created_at DESC
LIMIT $3`, ruleID, days, limit)
	if err != nil {
		return nil, fmt.Errorf("intercept prompt samples: %w", err)
	}
	defer rows.Close()
	out := []InterceptPromptSample{}
	for rows.Next() {
		var s InterceptPromptSample
		if err := rows.Scan(&s.PendingID, &s.ToolName, &s.Input); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
