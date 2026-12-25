package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrRiskMatchNotFound        = errors.New("risk match not found")
	ErrRiskRevisionConflict     = errors.New("risk match revision conflict")
	ErrRiskInvalidTransition    = errors.New("invalid risk triage transition")
	ErrRiskEvidenceReference    = errors.New("risk evidence requires a concrete reference and reason")
	ErrRiskFindingAssetMismatch = errors.New("finding does not reference this risk match asset")
)

// RiskIntelQueueFilter narrows the triage queue. Zero values mean no filter.
type RiskIntelQueueFilter struct {
	CompanyID     int64
	AssetRefID    int64
	State         string
	Evidence      string
	Exploit       string
	Severity      string
	KEVOnly       bool
	MinEPSS       float64
	Strength      string
	Query         string
	ReviewVerdict string
	ReviewStatus  string
	Linked        *bool
	Limit         int
	Offset        int
}

// RiskIntelQueueItem is one actionable CVE-to-asset match. Evidence and
// exploitability are deliberately separate from the human triage state.
type RiskIntelQueueItem struct {
	ID                  int64    `json:"id"`
	CVEID               string   `json:"cve_id"`
	Title               string   `json:"title"`
	Description         string   `json:"description"`
	Vendor              string   `json:"vendor"`
	Product             string   `json:"product"`
	Severity            string   `json:"severity"`
	CVSS                float64  `json:"cvss"`
	EPSS                float64  `json:"epss"`
	EPSSPercentile      float64  `json:"epss_percentile"`
	EPSSScored          bool     `json:"epss_scored"`
	KEV                 bool     `json:"kev"`
	KEVDueAt            string   `json:"kev_due_at,omitempty"`
	EvidenceLevel       string   `json:"evidence_level"`
	ExploitabilityState string   `json:"exploitability_state"`
	TriageState         string   `json:"triage_state"`
	Revision            int64    `json:"revision"`
	MatchReasons        []string `json:"match_reasons"`
	MatchStrength       string   `json:"match_strength"`
	MatcherVersion      string   `json:"matcher_version"`
	Active              bool     `json:"active"`
	FirstMatchedAt      string   `json:"first_matched_at"`
	LastMatchedAt       string   `json:"last_matched_at"`
	ClearedAt           string   `json:"cleared_at,omitempty"`
	TriageUpdatedAt     string   `json:"triage_updated_at,omitempty"`
	TriageUpdatedBy     int64    `json:"triage_updated_by,omitempty"`
	TriageReason        string   `json:"triage_reason"`
	TriageSource        string   `json:"triage_source,omitempty"`
	TriageRuleID        string   `json:"triage_rule_id,omitempty"`
	AssetRefID          int64    `json:"asset_ref_id"`
	Plane               string   `json:"plane"`
	AssetKind           string   `json:"asset_kind"`
	AssetName           string   `json:"asset_name"`
	AssetURL            string   `json:"asset_url,omitempty"`
	AssetIP             string   `json:"asset_ip,omitempty"`
	AssetPort           int      `json:"asset_port,omitempty"`
	CompanyID           int64    `json:"company_id"`
	CompanyName         string   `json:"company_name"`
	LinkedFindingCount  int      `json:"linked_finding_count"`
	Archived            bool     `json:"archived"`
	// VerificationKind/Status describe an in-flight read-only or POC
	// verification for this match. Empty when nothing is queued or running;
	// finished outcomes live on evidence_level / exploitability_state.
	VerificationKind   string           `json:"verification_kind,omitempty"`
	VerificationStatus string           `json:"verification_status,omitempty"`
	ReviewDigest       string           `json:"-"`
	Review             *RiskReviewBrief `json:"review"`
	RuleReview         *RiskReviewBrief `json:"rule_review,omitempty"`
}

// RiskIntelQueuePage is the queue response. Counts contains the four active
// triage states plus inactive history for the same company/asset/evidence/
// search scope, before the state filter. StrengthCounts uses the same scope
// with the selected state, before the strength filter.
type RiskIntelQueuePage struct {
	Items          []RiskIntelQueueItem `json:"items"`
	Total          int                  `json:"total"`
	Limit          int                  `json:"limit"`
	Offset         int                  `json:"offset"`
	Counts         map[string]int       `json:"counts"`
	StrengthCounts map[string]int       `json:"strength_counts"`
}

type RiskIntelFindingLink struct {
	ID         int64  `json:"id"`
	MatchID    int64  `json:"match_id"`
	CVEID      string `json:"cve_id"`
	AssetRefID int64  `json:"asset_ref_id"`
	FindingID  int64  `json:"finding_id"`
	Source     string `json:"source"`
	Note       string `json:"note"`
	CreatedAt  string `json:"created_at"`
	Name       string `json:"finding_name"`
	Severity   string `json:"finding_severity"`
	Status     string `json:"finding_status"`
	IssueKey   string `json:"issue_key,omitempty"`
}

type RiskIntelMatchEvent struct {
	ID                 int64  `json:"id"`
	EventKind          string `json:"event_kind"`
	FromTriageState    string `json:"from_triage_state,omitempty"`
	ToTriageState      string `json:"to_triage_state,omitempty"`
	FromEvidenceLevel  string `json:"from_evidence_level,omitempty"`
	ToEvidenceLevel    string `json:"to_evidence_level,omitempty"`
	FromExploitability string `json:"from_exploitability_state,omitempty"`
	ToExploitability   string `json:"to_exploitability_state,omitempty"`
	ReferenceKind      string `json:"reference_kind,omitempty"`
	ReferenceID        *int64 `json:"reference_id,omitempty"`
	Reason             string `json:"reason"`
	ActorUserID        *int64 `json:"actor_user_id,omitempty"`
	ActorKind          string `json:"actor_kind,omitempty"`
	SuggestionID       *int64 `json:"suggestion_id,omitempty"`
	TaskID             *int64 `json:"task_id,omitempty"`
	CreatedAt          string `json:"created_at"`
}

type RiskIntelMatchDetail struct {
	Match          RiskIntelQueueItem        `json:"match"`
	Links          []RiskIntelFindingLink    `json:"links"`
	History        []RiskIntelMatchEvent     `json:"history"`
	Suggestions    []RiskReviewSuggestion    `json:"review_suggestions"`
	Verifications  []RiskVerificationRequest `json:"verifications"`
	ValidationJobs []RiskValidationJob       `json:"validation_jobs"`
}

type RiskIntelEvidenceInput struct {
	EvidenceLevel       string
	ExploitabilityState string
	ReferenceKind       string
	ReferenceID         int64
	Reason              string
}

func validRiskTriageState(state string) bool {
	switch state {
	case "pending_review", "in_review", "ignored", "closed":
		return true
	}
	return false
}

func validRiskTriageTransition(from, to string) bool {
	if from == to {
		return false
	}
	switch from {
	case "pending_review":
		return to == "in_review" || to == "ignored" || to == "closed"
	case "in_review":
		return to == "pending_review" || to == "ignored" || to == "closed"
	case "ignored", "closed":
		return to == "pending_review"
	}
	return false
}

func validRiskEvidenceLevel(level string) bool {
	switch level {
	case "fingerprint_matched", "confirmed_present", "confirmed_exploited":
		return true
	}
	return false
}

func validRiskExploitabilityState(state string) bool {
	switch state {
	case "not_tested", "inconclusive", "verified", "failed":
		return true
	}
	return false
}

// riskFindingIssueKeySQL maps a risk_intel_finding_links row aliased "l" to a
// typed issue key: the active issue that currently contains the linked
// finding, otherwise the finding itself. The prefix keeps case ids and finding
// ids from colliding (they come from independent sequences).
const riskFindingIssueKeySQL = `COALESCE(
    (SELECT 'case:' || c.id FROM finding_case_members m JOIN finding_cases c ON c.id = m.case_id
      WHERE m.finding_id = l.finding_id AND c.state = 'active' LIMIT 1),
    'finding:' || l.finding_id::text)`

const riskQueueSelect = `
SELECT m.id, m.cve_id, c.title, c.description, c.vendor, c.product,
       c.severity, c.cvss, c.epss, c.epss_percentile, c.epss_scored,
       c.kev_added_at IS NOT NULL, COALESCE(c.kev_due_at::text, ''),
       m.evidence_level, m.exploitability_state, m.triage_state, m.revision,
       array_to_json(m.match_reasons)::text, m.matcher_version, m.active,
       to_char(m.first_matched_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       to_char(m.last_matched_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       COALESCE(to_char(m.cleared_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(to_char(m.triage_updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       COALESCE(m.triage_updated_by, 0), m.triage_reason,
       r.id, r.plane, r.kind, COALESCE(NULLIF(r.display_name, ''), NULLIF(r.ref_key, ''), ''),
       COALESCE(a.url, ''), COALESCE(a.ip, ''), COALESCE(a.port, 0),
       COALESCE(s.company_id, 0), COALESCE(co.name, ''),
       (SELECT COUNT(DISTINCT ` + riskFindingIssueKeySQL + `) FROM risk_intel_finding_links l WHERE l.match_id=m.id),
	r.archived_at IS NOT NULL, COALESCE(m.review_facts_digest, ''),
	COALESCE(m.triage_source, ''), COALESCE(m.triage_rule_id, '')
FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id=m.cve_id
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
LEFT JOIN companies co ON co.id=s.company_id
LEFT JOIN assets a ON r.plane='external' AND a.id=r.local_id`

func scanRiskQueueRows(rows *sql.Rows) ([]RiskIntelQueueItem, error) {
	defer rows.Close()
	items := []RiskIntelQueueItem{}
	for rows.Next() {
		var item RiskIntelQueueItem
		var matchReasons string
		if err := rows.Scan(
			&item.ID, &item.CVEID, &item.Title, &item.Description, &item.Vendor, &item.Product,
			&item.Severity, &item.CVSS, &item.EPSS, &item.EPSSPercentile, &item.EPSSScored,
			&item.KEV, &item.KEVDueAt, &item.EvidenceLevel, &item.ExploitabilityState,
			&item.TriageState, &item.Revision, &matchReasons, &item.MatcherVersion,
			&item.Active, &item.FirstMatchedAt, &item.LastMatchedAt, &item.ClearedAt,
			&item.TriageUpdatedAt, &item.TriageUpdatedBy, &item.TriageReason,
			&item.AssetRefID, &item.Plane, &item.AssetKind, &item.AssetName,
			&item.AssetURL, &item.AssetIP, &item.AssetPort, &item.CompanyID,
			&item.CompanyName, &item.LinkedFindingCount, &item.Archived, &item.ReviewDigest,
			&item.TriageSource, &item.TriageRuleID,
		); err != nil {
			return nil, err
		}
		if item.MatchReasons == nil {
			item.MatchReasons = []string{}
		}
		_ = json.Unmarshal([]byte(matchReasons), &item.MatchReasons)
		if item.MatchReasons == nil {
			item.MatchReasons = []string{}
		}
		item.MatchStrength = RiskMatchStrengthFromReasons(item.MatchReasons)
		items = append(items, item)
	}
	return items, rows.Err()
}

func riskQueueWhere(filter RiskIntelQueueFilter, includeState bool) (string, []any) {
	conds := []string{}
	args := []any{}
	add := func(value any, condition string) {
		args = append(args, value)
		conds = append(conds, fmt.Sprintf(condition, len(args)))
	}
	if filter.CompanyID > 0 {
		add(filter.CompanyID, "s.kind='company' AND s.company_id=$%d")
	}
	if filter.AssetRefID > 0 {
		add(filter.AssetRefID, "r.id=$%d")
	}
	inactiveOnly := filter.State == "inactive"
	if inactiveOnly {
		conds = append(conds, "NOT m.active")
	} else {
		conds = append(conds, "m.active")
	}
	if includeState && filter.State != "" && !inactiveOnly {
		add(filter.State, "m.triage_state=$%d")
	}
	if filter.Evidence != "" {
		add(filter.Evidence, "m.evidence_level=$%d")
	}
	if filter.Exploit != "" {
		add(filter.Exploit, "m.exploitability_state=$%d")
	}
	if filter.Severity != "" {
		add(filter.Severity, "c.severity=$%d")
	}
	if filter.KEVOnly {
		conds = append(conds, "c.kev_added_at IS NOT NULL")
	}
	if filter.MinEPSS > 0 {
		add(filter.MinEPSS, "c.epss_scored AND c.epss >= $%d")
	}
	switch filter.Strength {
	case "":
	case "reliable":
		conds = append(conds, "NOT ("+riskMatchStrengthSQL("m")+" = 'weak')")
	case RiskMatchStrengthStrong, RiskMatchStrengthMedium, RiskMatchStrengthWeak:
		conds = append(conds, riskMatchStrengthSQL("m")+" = '"+filter.Strength+"'")
	default:
		conds = append(conds, "FALSE")
	}
	if filter.Query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(filter.Query)
		args = append(args, "%"+escaped+"%")
		placeholder := len(args)
		conds = append(conds, fmt.Sprintf(`(m.cve_id ILIKE $%d ESCAPE '\' OR c.title ILIKE $%d ESCAPE '\' OR c.vendor ILIKE $%d ESCAPE '\' OR c.product ILIKE $%d ESCAPE '\' OR r.display_name ILIKE $%d ESCAPE '\')`,
			placeholder, placeholder, placeholder, placeholder, placeholder))
	}
	if filter.Linked != nil {
		if *filter.Linked {
			conds = append(conds, "EXISTS (SELECT 1 FROM risk_intel_finding_links l WHERE l.match_id=m.id)")
		} else {
			conds = append(conds, "NOT EXISTS (SELECT 1 FROM risk_intel_finding_links l WHERE l.match_id=m.id)")
		}
	}
	// effectiveRiskReviewSQL matches a suggestion that is active, fresh against
	// the snapshot, and preferred by source (fresh AI beats fresh rule).
	effectiveRiskReviewSQL := `(
		SELECT s.id FROM risk_review_suggestions s
		WHERE s.match_id = m.id AND s.status = 'active'
		  AND m.review_facts_digest <> '' AND s.facts_digest = m.review_facts_digest
		ORDER BY CASE s.source WHEN 'ai' THEN 0 ELSE 1 END, s.created_at DESC, s.id DESC
		LIMIT 1)`
	if v := strings.TrimSpace(filter.ReviewVerdict); v != "" {
		if v == "none" {
			conds = append(conds, "NOT EXISTS "+effectiveRiskReviewSQL)
		} else {
			add(v, "EXISTS (SELECT 1 FROM risk_review_suggestions rs WHERE rs.id = "+effectiveRiskReviewSQL+" AND rs.verdict = $%d)")
		}
	}
	switch strings.TrimSpace(filter.ReviewStatus) {
	case "":
	case "any":
		conds = append(conds, "EXISTS "+effectiveRiskReviewSQL)
	case "none":
		conds = append(conds, "NOT EXISTS "+effectiveRiskReviewSQL)
	case "stale":
		conds = append(conds, "NOT EXISTS "+effectiveRiskReviewSQL+` AND EXISTS (
			SELECT 1 FROM risk_review_suggestions s WHERE s.match_id = m.id AND s.status = 'active')`)
	case "outdated":
		add(RiskReviewRulesetVersion, "EXISTS (SELECT 1 FROM risk_review_suggestions rs WHERE rs.id = "+effectiveRiskReviewSQL+
			" AND ((rs.source = 'rule' AND rs.ruleset_version <> $%d) OR (rs.source = 'ai' AND rs.prompt_version <> '"+RiskReviewPromptVersion+"')))")
	default:
		conds = append(conds, "FALSE")
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *RiskCalendarStore) ListQueue(ctx context.Context, filter RiskIntelQueueFilter) (*RiskIntelQueuePage, error) {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	where, args := riskQueueWhere(filter, true)
	page := &RiskIntelQueuePage{
		Items:          []RiskIntelQueueItem{},
		Limit:          filter.Limit,
		Offset:         filter.Offset,
		Counts:         map[string]int{},
		StrengthCounts: map[string]int{},
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id=m.cve_id
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id`+where, args...).Scan(&page.Total); err != nil {
		return nil, err
	}
	queryArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, riskQueueSelect+where+
		fmt.Sprintf(" ORDER BY CASE m.triage_state WHEN 'in_review' THEN 0 WHEN 'pending_review' THEN 1 ELSE 2 END, %s, c.kev_added_at IS NULL, c.epss DESC, c.cvss DESC, m.id DESC LIMIT $%d OFFSET $%d", riskMatchStrengthOrderSQL("m"), len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return nil, err
	}
	page.Items, err = scanRiskQueueRows(rows)
	if err != nil {
		return nil, err
	}
	if err := s.attachRiskVerificationStates(ctx, page.Items); err != nil {
		return nil, err
	}
	if err := s.attachRiskReviewBriefs(ctx, page.Items); err != nil {
		return nil, err
	}

	// Active triage counts always describe active rows, even while the
	// operator is viewing inactive history.
	countFilter := filter
	countFilter.State = ""
	countWhere, countArgs := riskQueueWhere(countFilter, false)
	countRows, err := s.db.QueryContext(ctx, `SELECT m.triage_state, COUNT(*) FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id=m.cve_id
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id`+countWhere+` GROUP BY m.triage_state`, countArgs...)
	if err != nil {
		return nil, err
	}
	defer countRows.Close()
	for countRows.Next() {
		var state string
		var count int
		if err := countRows.Scan(&state, &count); err != nil {
			return nil, err
		}
		page.Counts[state] = count
	}
	if err := countRows.Err(); err != nil {
		return nil, err
	}

	// Strength counts describe the same state and scope as the page while
	// ignoring the strength filter itself. The UI can therefore explain what
	// is currently visible and exactly how many legacy fallback rows are hidden.
	strengthFilter := filter
	strengthFilter.Strength = ""
	strengthWhere, strengthArgs := riskQueueWhere(strengthFilter, true)
	strengthRows, err := s.db.QueryContext(ctx, `SELECT `+riskMatchStrengthSQL("m")+` AS strength, COUNT(*) FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id=m.cve_id
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id`+strengthWhere+` GROUP BY 1`, strengthArgs...)
	if err != nil {
		return nil, err
	}
	for strengthRows.Next() {
		var strength string
		var count int
		if err := strengthRows.Scan(&strength, &count); err != nil {
			strengthRows.Close()
			return nil, err
		}
		page.StrengthCounts[strength] = count
	}
	strengthRows.Close()
	if err := strengthRows.Err(); err != nil {
		return nil, err
	}

	// Inactive history is a separate tab, not a triage state. Count it with
	// the same non-state filters so the tab stays accurate regardless of
	// which state is currently selected.
	inactiveFilter := filter
	inactiveFilter.State = "inactive"
	inactiveWhere, inactiveArgs := riskQueueWhere(inactiveFilter, false)
	var inactiveCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id=m.cve_id
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id`+inactiveWhere, inactiveArgs...).Scan(&inactiveCount); err != nil {
		return nil, err
	}
	page.Counts["inactive"] = inactiveCount
	return page, nil
}

func (s *RiskCalendarStore) GetMatch(ctx context.Context, id int64) (*RiskIntelMatchDetail, error) {
	rows, err := s.db.QueryContext(ctx, riskQueueSelect+` WHERE m.id=$1`, id)
	if err != nil {
		return nil, err
	}
	items, err := scanRiskQueueRows(rows)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrRiskMatchNotFound
	}
	detail := &RiskIntelMatchDetail{Match: items[0], Links: []RiskIntelFindingLink{}, History: []RiskIntelMatchEvent{},
		Suggestions: []RiskReviewSuggestion{}, Verifications: []RiskVerificationRequest{}, ValidationJobs: []RiskValidationJob{}}
	one := []RiskIntelQueueItem{detail.Match}
	if err := s.attachRiskReviewBriefs(ctx, one); err != nil {
		return nil, err
	}
	detail.Match = one[0]
	if detail.Suggestions, err = s.ListRiskReviewSuggestions(ctx, id, detail.Match.ReviewDigest); err != nil {
		return nil, err
	}
	if detail.Verifications, err = s.ListRiskVerificationRequestsByMatch(ctx, id, 10); err != nil {
		return nil, err
	}
	if detail.ValidationJobs, err = s.ListRiskValidationJobsByMatch(ctx, id, 10); err != nil {
		return nil, err
	}
	linkRows, err := s.db.QueryContext(ctx, `
SELECT l.id,l.match_id,l.cve_id,l.asset_ref_id,l.finding_id,l.source,l.note,
       to_char(l.created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),
       COALESCE(f.name,''),COALESCE(f.severity,''),COALESCE(f.status,''),`+riskFindingIssueKeySQL+`
FROM risk_intel_finding_links l JOIN findings f ON f.id=l.finding_id
WHERE l.match_id=$1 ORDER BY l.created_at DESC,l.id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer linkRows.Close()
	for linkRows.Next() {
		var link RiskIntelFindingLink
		if err := linkRows.Scan(&link.ID, &link.MatchID, &link.CVEID, &link.AssetRefID, &link.FindingID,
			&link.Source, &link.Note, &link.CreatedAt, &link.Name, &link.Severity, &link.Status, &link.IssueKey); err != nil {
			return nil, err
		}
		detail.Links = append(detail.Links, link)
	}
	if err := linkRows.Err(); err != nil {
		return nil, err
	}
	eventRows, err := s.db.QueryContext(ctx, `
SELECT id,event_kind,from_triage_state,to_triage_state,from_evidence_level,to_evidence_level,
       from_exploitability_state,to_exploitability_state,reference_kind,reference_id,reason,
       actor_user_id, COALESCE(actor_kind,'user'), suggestion_id, task_id,
       to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')
FROM risk_intel_match_events WHERE match_id=$1 ORDER BY created_at DESC,id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer eventRows.Close()
	for eventRows.Next() {
		var event RiskIntelMatchEvent
		var refID, actorID, suggestionID, taskID sql.NullInt64
		if err := eventRows.Scan(&event.ID, &event.EventKind, &event.FromTriageState, &event.ToTriageState,
			&event.FromEvidenceLevel, &event.ToEvidenceLevel, &event.FromExploitability,
			&event.ToExploitability, &event.ReferenceKind, &refID, &event.Reason, &actorID,
			&event.ActorKind, &suggestionID, &taskID, &event.CreatedAt); err != nil {
			return nil, err
		}
		if refID.Valid {
			v := refID.Int64
			event.ReferenceID = &v
		}
		if actorID.Valid {
			v := actorID.Int64
			event.ActorUserID = &v
		}
		if suggestionID.Valid {
			v := suggestionID.Int64
			event.SuggestionID = &v
		}
		if taskID.Valid {
			v := taskID.Int64
			event.TaskID = &v
		}
		detail.History = append(detail.History, event)
	}
	return detail, eventRows.Err()
}

type riskMatchState struct {
	ID, AssetRefID, Revision, TriageUpdatedBy int64
	CVEID, Evidence, Exploitability, Triage   string
}

func scanRiskMatchState(tx *sql.Tx, id int64) (*riskMatchState, error) {
	state := &riskMatchState{}
	err := tx.QueryRow(`SELECT id,cve_id,asset_ref_id,evidence_level,exploitability_state,
		triage_state,revision,COALESCE(triage_updated_by,0)
	FROM risk_intel_matches WHERE id=$1 FOR UPDATE`, id).Scan(
		&state.ID, &state.CVEID, &state.AssetRefID, &state.Evidence, &state.Exploitability,
		&state.Triage, &state.Revision, &state.TriageUpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskMatchNotFound
	}
	return state, err
}

func (s *RiskCalendarStore) TransitionTriage(ctx context.Context, id, revision int64, state, reason string, actorUserID *int64) (*RiskIntelQueueItem, error) {
	reason = strings.TrimSpace(reason)
	if !validRiskTriageState(state) {
		return nil, ErrRiskInvalidTransition
	}
	if (state == "ignored" || state == "closed") && reason == "" {
		return nil, fmt.Errorf("%w: a reason is required", ErrRiskInvalidTransition)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := scanRiskMatchState(tx, id)
	if err != nil {
		return nil, err
	}
	if current.Revision != revision {
		return nil, ErrRiskRevisionConflict
	}
	if !validRiskTriageTransition(current.Triage, state) {
		return nil, ErrRiskInvalidTransition
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	if _, err := tx.Exec(`UPDATE risk_intel_matches
SET triage_state=$1,revision=revision+1,triage_updated_at=now(),triage_updated_by=$2,triage_reason=$3,
    triage_source='human',triage_rule_id='',triage_rule_digest=''
WHERE id=$4 AND revision=$5`, state, actor, reason, id, revision); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO risk_intel_match_events
(match_id,cve_id,asset_ref_id,event_kind,from_triage_state,to_triage_state,reason,actor_user_id)
VALUES($1,$2,$3,'triage',$4,$5,$6,$7)`, id, current.CVEID, current.AssetRefID, current.Triage, state, reason, actor); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, err := s.GetMatch(ctx, id)
	if err != nil {
		return nil, err
	}
	return &detail.Match, nil
}

func (s *RiskCalendarStore) UpdateEvidence(ctx context.Context, id, revision int64, in RiskIntelEvidenceInput, actorUserID *int64) (*RiskIntelQueueItem, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	in.ReferenceKind = strings.TrimSpace(in.ReferenceKind)
	if in.ReferenceKind == "" || in.ReferenceID <= 0 || in.Reason == "" || !validRiskEvidenceLevel(in.EvidenceLevel) || !validRiskExploitabilityState(in.ExploitabilityState) {
		return nil, ErrRiskEvidenceReference
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := scanRiskMatchState(tx, id)
	if err != nil {
		return nil, err
	}
	if current.Revision != revision {
		return nil, ErrRiskRevisionConflict
	}
	if in.EvidenceLevel != current.Evidence && in.EvidenceLevel != "fingerprint_matched" {
		if err := validateRiskEvidenceReferenceTx(tx, in.ReferenceKind, in.ReferenceID, current.AssetRefID); err != nil {
			return nil, err
		}
	}
	if in.ExploitabilityState == "verified" || in.ExploitabilityState == "failed" {
		if err := validateRiskEvidenceReferenceTx(tx, in.ReferenceKind, in.ReferenceID, current.AssetRefID); err != nil {
			return nil, err
		}
	}
	if in.EvidenceLevel == current.Evidence && in.ExploitabilityState == current.Exploitability {
		return nil, ErrRiskInvalidTransition
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	if _, err := tx.Exec(`UPDATE risk_intel_matches
SET evidence_level=$1,exploitability_state=$2,revision=revision+1
WHERE id=$3 AND revision=$4`, in.EvidenceLevel, in.ExploitabilityState, id, revision); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO risk_intel_match_events
(match_id,cve_id,asset_ref_id,event_kind,from_evidence_level,to_evidence_level,
 from_exploitability_state,to_exploitability_state,reference_kind,reference_id,reason,actor_user_id)
VALUES($1,$2,$3,'evidence',$4,$5,$6,$7,$8,$9,$10,$11)`, id, current.CVEID, current.AssetRefID,
		current.Evidence, in.EvidenceLevel, current.Exploitability, in.ExploitabilityState,
		in.ReferenceKind, in.ReferenceID, in.Reason, actor); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, err := s.GetMatch(ctx, id)
	if err != nil {
		return nil, err
	}
	return &detail.Match, nil
}

func validateRiskEvidenceReferenceTx(tx *sql.Tx, kind string, referenceID, assetRefID int64) error {
	switch kind {
	case "finding":
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM findings f JOIN finding_asset_refs far ON far.finding_id=f.id
			WHERE f.id=$1 AND far.asset_ref_id=$2
		)`, referenceID, assetRefID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrRiskFindingAssetMismatch
		}
	case "verification":
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (
			SELECT 1
			FROM finding_retests rt
			JOIN finding_asset_refs far ON far.finding_id=rt.finding_id
			WHERE rt.id=$1 AND far.asset_ref_id=$2
			  AND rt.status='completed' AND rt.verdict <> ''
		)`, referenceID, assetRefID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrRiskFindingAssetMismatch
		}
	case "component":
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM asset_observations
			WHERE id=$1 AND asset_ref_id=$2
		)`, referenceID, assetRefID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrRiskFindingAssetMismatch
		}
	case "scan_candidate":
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (
			SELECT 1
			FROM scan_candidates c
			JOIN risk_validation_jobs v ON v.scan_job_id = c.job_id
			WHERE c.id=$1 AND v.asset_ref_id=$2
			  AND v.status='completed' AND v.result='confirmed'
		)`, referenceID, assetRefID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrRiskFindingAssetMismatch
		}
	case "scan_job":
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM risk_validation_jobs v
			WHERE v.scan_job_id=$1 AND v.asset_ref_id=$2
			  AND v.status='completed' AND v.result IN ('not_reproduced', 'inconclusive')
		)`, referenceID, assetRefID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrRiskFindingAssetMismatch
		}
	default:
		return ErrRiskEvidenceReference
	}
	return nil
}

func (s *RiskCalendarStore) LinkFinding(ctx context.Context, matchID, findingID int64, note, idempotencyKey string, actorUserID *int64) (*RiskIntelFindingLink, error) {
	if findingID <= 0 {
		return nil, ErrRiskFindingAssetMismatch
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return nil, err
	}
	var matching bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_asset_refs WHERE finding_id=$1 AND asset_ref_id=$2)`,
		findingID, current.AssetRefID).Scan(&matching); err != nil {
		return nil, err
	}
	if !matching {
		return nil, ErrRiskFindingAssetMismatch
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	var linkID int64
	err = tx.QueryRow(`INSERT INTO risk_intel_finding_links
(match_id,cve_id,asset_ref_id,finding_id,source,idempotency_key,note,actor_user_id)
VALUES($1,$2,$3,$4,'manual',NULLIF($5,''),$6,$7)
ON CONFLICT (match_id,finding_id) DO UPDATE SET note=CASE WHEN risk_intel_finding_links.note='' THEN EXCLUDED.note ELSE risk_intel_finding_links.note END
RETURNING id`, matchID, current.CVEID, current.AssetRefID, findingID, strings.TrimSpace(idempotencyKey), strings.TrimSpace(note), actor).Scan(&linkID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO risk_intel_match_events
(match_id,cve_id,asset_ref_id,event_kind,reference_kind,reference_id,reason,actor_user_id)
SELECT $1,$2,$3,'finding_link','finding',$4,$5,$6
WHERE NOT EXISTS (
	SELECT 1 FROM risk_intel_match_events e
	WHERE e.match_id=$1 AND e.event_kind='finding_link' AND e.reference_kind='finding' AND e.reference_id=$4
)`, matchID, current.CVEID, current.AssetRefID, findingID, strings.TrimSpace(note), actor); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, err := s.GetMatch(ctx, matchID)
	if err != nil {
		return nil, err
	}
	for i := range detail.Links {
		if detail.Links[i].ID == linkID {
			return &detail.Links[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

// CreateFindingFromRisk creates one explicit CVE-linked finding inside the same
// transaction as its link. Repeated idempotency keys, or an already linked
// finding for this CVE+asset, return the existing link without creating a
// duplicate.
func (s *RiskCalendarStore) CreateFindingFromRisk(ctx context.Context, matchID, taskID int64, note, idempotencyKey string, actorUserID *int64) (*RiskIntelFindingLink, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("task id is required")
	}
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return nil, err
	}
	var existingID int64
	err = tx.QueryRow(`SELECT id FROM risk_intel_finding_links
		WHERE match_id=$1
		ORDER BY CASE WHEN idempotency_key=$2 THEN 0 ELSE 1 END, id
		LIMIT 1`, matchID, idempotencyKey).Scan(&existingID)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		detail, err := s.GetMatch(ctx, matchID)
		if err != nil {
			return nil, err
		}
		for i := range detail.Links {
			if detail.Links[i].ID == existingID {
				return &detail.Links[i], nil
			}
		}
		return nil, sql.ErrNoRows
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var title, description, severity string
	if err := tx.QueryRow(`SELECT COALESCE(NULLIF(title,cve_id),''),COALESCE(description,''),COALESCE(severity,'medium')
		FROM risk_intel_cves WHERE cve_id=$1`, current.CVEID).Scan(&title, &description, &severity); err != nil {
		return nil, err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = current.CVEID + " matched by vulnerability intelligence"
	}
	if !ValidSeverity(strings.ToLower(severity)) {
		severity = SeverityMedium
	} else {
		severity = strings.ToLower(severity)
	}
	taskRef := taskID
	findingID, _, err := insertFindingRow(tx, findingInsert{
		taskID: &taskRef, vulnclass: "Risk intelligence", name: current.CVEID,
		severity: severity, summary: title, evidence: description, worker: "risk-intel",
		assetIDsJSON: "[]", assetRefIDs: []int64{current.AssetRefID},
		assetRefSource: "risk_intel", forceRegister: true,
	})
	if err != nil {
		return nil, err
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	var linkID int64
	if err := tx.QueryRow(`INSERT INTO risk_intel_finding_links
(match_id,cve_id,asset_ref_id,finding_id,source,idempotency_key,note,actor_user_id)
VALUES($1,$2,$3,$4,'created_from_risk',NULLIF($5,''),$6,$7) RETURNING id`,
		matchID, current.CVEID, current.AssetRefID, findingID, idempotencyKey, strings.TrimSpace(note), actor).Scan(&linkID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO risk_intel_match_events
(match_id,cve_id,asset_ref_id,event_kind,reference_kind,reference_id,reason,actor_user_id)
VALUES($1,$2,$3,'finding_create','finding',$4,$5,$6)`,
		matchID, current.CVEID, current.AssetRefID, findingID, strings.TrimSpace(note), actor); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, err := s.GetMatch(ctx, matchID)
	if err != nil {
		return nil, err
	}
	for i := range detail.Links {
		if detail.Links[i].ID == linkID {
			return &detail.Links[i], nil
		}
	}
	return nil, sql.ErrNoRows
}
