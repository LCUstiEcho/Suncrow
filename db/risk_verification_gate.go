package db

import "context"

// RiskVerificationGate aggregates why fresh verification candidates can or
// cannot enter the automatic read-only verification worker. The worker still
// performs the authoritative per-target authorization check.
type RiskVerificationGate struct {
	Candidates int            `json:"candidates"`
	ScopeReady int            `json:"scope_ready"`
	Blocked    map[string]int `json:"blocked"`
}

func (s *RiskCalendarStore) RiskVerificationGate(ctx context.Context, companyID int64) (*RiskVerificationGate, error) {
	out := &RiskVerificationGate{Blocked: map[string]int{}}
	companyCond := ""
	args := []any{}
	if companyID > 0 {
		companyCond = " AND sc.kind = 'company' AND sc.company_id = $1"
		args = append(args, companyID)
	}
	rows, err := s.db.QueryContext(ctx, `
WITH fresh AS (
    SELECT DISTINCT ON (s.match_id)
           s.match_id
    FROM risk_review_suggestions s
    JOIN risk_intel_matches m ON m.id = s.match_id
    WHERE s.status = 'active'
      AND m.active
      AND m.review_facts_digest <> ''
      AND s.facts_digest = m.review_facts_digest
      AND s.verdict IN ('likely_affected', 'needs_verification')
      AND s.recommended_action = 'verify'
      AND NOT EXISTS (
          SELECT 1 FROM risk_verification_requests v
          WHERE v.match_id = s.match_id AND v.created_at >= s.created_at
      )
    ORDER BY s.match_id, CASE s.source WHEN 'ai' THEN 0 ELSE 1 END, s.created_at DESC, s.id DESC
), classified AS (
    SELECT CASE
        WHEN sc.kind <> 'company' OR COALESCE(sc.company_id, 0) <= 0 THEN 'company_scope_missing'
        WHEN NOT EXISTS (
            SELECT 1 FROM company_authorizations a
            WHERE a.company_id = sc.company_id
              AND a.status = 'active'
              AND a.starts_at <= now()
              AND a.ends_at > now()
        ) THEN 'company_authorization_missing'
        WHEN NOT EXISTS (
            SELECT 1 FROM company_scope cs
            WHERE cs.company_id = sc.company_id
              AND cs.approved_by_operator
              AND cs.kind IN ('domain', 'ip', 'cidr')
        ) THEN 'approved_scope_missing'
        ELSE 'scope_ready'
    END AS gate
    FROM fresh f
    JOIN risk_intel_matches m ON m.id = f.match_id
    JOIN asset_refs r ON r.id = m.asset_ref_id
    JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
    WHERE r.plane = 'external'`+companyCond+`
)
SELECT gate, COUNT(*) FROM classified GROUP BY gate`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gate string
		var count int
		if err := rows.Scan(&gate, &count); err != nil {
			return nil, err
		}
		out.Candidates += count
		if gate == "scope_ready" {
			out.ScopeReady += count
		} else {
			out.Blocked[gate] += count
		}
	}
	return out, rows.Err()
}
