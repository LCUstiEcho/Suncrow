package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	RiskReviewRulesetVersion = "risk-review-rules-v2"
	RiskReviewPromptVersion  = "risk-review-prompt-v1"
	RiskReviewMaxIDsPerRun   = 200
)

const (
	RiskReviewSourceRule = "rule"
	RiskReviewSourceAI   = "ai"
)

var (
	ErrRiskReviewSuggestionNotFound = errors.New("risk review suggestion not found")
	ErrRiskReviewSuggestionMismatch = errors.New("risk review suggestion does not belong to this match")
	ErrRiskReviewSuggestionState    = errors.New("risk review suggestion is not active")
	ErrRiskReviewSuggestionStale    = errors.New("risk review suggestion is stale")
	ErrRiskReviewRunNotFound        = errors.New("risk review run not found")
	ErrRiskReviewRunState           = errors.New("risk review run is not in a valid state")
	ErrRiskVerificationNotFound     = errors.New("risk verification request not found")
	ErrRiskVerificationState        = errors.New("risk verification request is not in a valid state")
	ErrRiskVerificationLimit        = errors.New("risk verification concurrency limit reached")
	ErrRiskReviewInvalidInput       = errors.New("invalid risk review input")
)

// RiskReviewRef is a citation reference. Models occasionally emit numeric ids
// where the protocol asks for strings; both are normalised to a string.
type RiskReviewRef string

func (r *RiskReviewRef) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*r = RiskReviewRef(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err == nil {
		*r = RiskReviewRef(n.String())
		return nil
	}
	return fmt.Errorf("citation ref must be a string or number")
}

type RiskReviewCitation struct {
	Kind string        `json:"kind"`
	Ref  RiskReviewRef `json:"ref"`
}

type RiskReviewVerificationPlan struct {
	Goal   string   `json:"goal"`
	Checks []string `json:"checks"`
}

// RiskReviewBrief is the compact per-match summary surfaced in the queue.
type RiskReviewBrief struct {
	SuggestionID      int64  `json:"suggestion_id"`
	Source            string `json:"source"`
	Verdict           string `json:"verdict"`
	Confidence        string `json:"confidence"`
	RecommendedAction string `json:"recommended_action,omitempty"`
	Status            string `json:"status"`
	Stale             bool   `json:"stale"`
	Outdated          bool   `json:"outdated"`
}

type RiskReviewSuggestion struct {
	ID                int64                       `json:"id"`
	MatchID           int64                       `json:"match_id"`
	CVEID             string                      `json:"cve_id"`
	AssetRefID        int64                       `json:"asset_ref_id"`
	MatchRevision     int64                       `json:"match_revision"`
	FactsDigest       string                      `json:"-"`
	Source            string                      `json:"source"`
	RuleID            string                      `json:"rule_id,omitempty"`
	RulesetVersion    string                      `json:"ruleset_version,omitempty"`
	PromptVersion     string                      `json:"prompt_version,omitempty"`
	ModelProfileID    *int64                      `json:"model_profile_id,omitempty"`
	Verdict           string                      `json:"verdict"`
	Confidence        string                      `json:"confidence"`
	RecommendedAction string                      `json:"recommended_action"`
	ReasonCode        string                      `json:"reason_code,omitempty"`
	Reason            string                      `json:"reason"`
	MissingEvidence   []string                    `json:"missing_evidence"`
	Citations         []RiskReviewCitation        `json:"citations"`
	VerificationPlan  *RiskReviewVerificationPlan `json:"verification_plan,omitempty"`
	Status            string                      `json:"status"`
	DecidedBy         *int64                      `json:"decided_by,omitempty"`
	DecidedAt         string                      `json:"decided_at,omitempty"`
	CreatedAt         string                      `json:"created_at"`
	Stale             bool                        `json:"stale"`
	Outdated          bool                        `json:"outdated"`
}

type RiskReviewSuggestionInput struct {
	MatchID           int64
	FactsDigest       string
	MatchRevision     int64
	Source            string
	RuleID            string
	RulesetVersion    string
	PromptVersion     string
	ModelProfileID    *int64
	Verdict           string
	Confidence        string
	RecommendedAction string
	ReasonCode        string
	Reason            string
	MissingEvidence   []string
	Citations         []RiskReviewCitation
	VerificationPlan  *RiskReviewVerificationPlan
}

type RiskReviewFindingFact struct {
	ID       int64
	Status   string
	Severity string
	// IssueKey is the typed issue key (case:<id> or finding:<id>); FindingIDs
	// lists every linked observation folded into this fact.
	IssueKey   string
	FindingIDs []int64
}

type RiskReviewEvidenceFact struct {
	Kind       string
	ID         int64
	Conclusion string
}

// RiskReviewFacts is the canonical fact snapshot used by the digest, the rule
// engine and the AI evidence pack. DisplayName is intentionally excluded from
// the digest and from the model payload.
type RiskReviewFacts struct {
	MatchID             int64
	CVEID               string
	AssetRefID          int64
	CompanyID           int64
	Active              bool
	MatchReasons        []string
	MatcherVersion      string
	EvidenceLevel       string
	ExploitabilityState string
	TriageState         string
	TriageSource        string
	Revision            int64
	Plane               string
	Kind                string
	Archived            bool
	DisplayName         string
	CVETitle            string
	CVEDescription      string
	Vendor              string
	Product             string
	Severity            string
	CVSS                float64
	EPSS                float64
	KEV                 bool
	KEVDueAt            string
	CPEs                []string
	AssetURL            string
	AssetIP             string
	AssetPort           int
	ServiceProduct      string
	ServiceVersion      string
	ServiceCPE          []string
	Technologies        []string
	WebServer           string
	AppName             string
	ServiceName         string
	LinkedFindings      []RiskReviewFindingFact
	RecentEvidence      []RiskReviewEvidenceFact
	StoredDigest        string
	SyncedAt            string
}

func sortedCopy(values []string) []string {
	out := make([]string, len(values))
	copy(out, values)
	sort.Strings(out)
	return out
}

func riskTruncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Digest returns the sha256 of the canonical fact payload. It deliberately
// excludes rule/prompt/model versions and match.revision.
func (f RiskReviewFacts) Digest() string {
	type finding struct {
		ID         int64   `json:"id"`
		Status     string  `json:"status"`
		Severity   string  `json:"severity"`
		IssueKey   string  `json:"issue_key,omitempty"`
		FindingIDs []int64 `json:"finding_ids,omitempty"`
	}
	type evidence struct {
		Kind       string `json:"kind"`
		ID         int64  `json:"id"`
		Conclusion string `json:"conclusion"`
	}
	findings := make([]finding, 0, len(f.LinkedFindings))
	for _, item := range f.LinkedFindings {
		findings = append(findings, finding{ID: item.ID, Status: item.Status, Severity: item.Severity,
			IssueKey: item.IssueKey, FindingIDs: item.FindingIDs})
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].ID < findings[j].ID })
	evidenceItems := make([]evidence, 0, len(f.RecentEvidence))
	for _, item := range f.RecentEvidence {
		evidenceItems = append(evidenceItems, evidence{
			Kind: item.Kind, ID: item.ID, Conclusion: riskTruncateRunes(strings.TrimSpace(item.Conclusion), 200),
		})
	}
	sort.Slice(evidenceItems, func(i, j int) bool {
		if evidenceItems[i].Kind != evidenceItems[j].Kind {
			return evidenceItems[i].Kind < evidenceItems[j].Kind
		}
		return evidenceItems[i].ID < evidenceItems[j].ID
	})
	payload := struct {
		Version             string     `json:"v"`
		CVEID               string     `json:"cve_id"`
		MatchReasons        []string   `json:"match_reasons"`
		MatcherVersion      string     `json:"matcher_version"`
		Active              bool       `json:"active"`
		EvidenceLevel       string     `json:"evidence_level"`
		ExploitabilityState string     `json:"exploitability_state"`
		Title               string     `json:"cve_title"`
		Description         string     `json:"cve_description"`
		Vendor              string     `json:"cve_vendor"`
		Product             string     `json:"cve_product"`
		Severity            string     `json:"cve_severity"`
		CVSS                float64    `json:"cve_cvss"`
		EPSS                float64    `json:"cve_epss"`
		KEV                 bool       `json:"cve_kev"`
		KEVDueAt            string     `json:"cve_kev_due_at"`
		CPEs                []string   `json:"cve_cpes"`
		Kind                string     `json:"asset_kind"`
		Plane               string     `json:"asset_plane"`
		Archived            bool       `json:"asset_archived"`
		URL                 string     `json:"asset_url"`
		IP                  string     `json:"asset_ip"`
		Port                int        `json:"asset_port"`
		ServiceProduct      string     `json:"service_product"`
		ServiceVersion      string     `json:"service_version"`
		ServiceCPE          []string   `json:"service_cpe"`
		Technologies        []string   `json:"technologies"`
		WebServer           string     `json:"web_server"`
		AppName             string     `json:"app_name"`
		ServiceName         string     `json:"service_name"`
		Findings            []finding  `json:"linked_findings"`
		Evidence            []evidence `json:"recent_evidence"`
	}{
		Version: "v1", CVEID: f.CVEID, MatchReasons: sortedCopy(f.MatchReasons),
		MatcherVersion: f.MatcherVersion, Active: f.Active,
		EvidenceLevel: f.EvidenceLevel, ExploitabilityState: f.ExploitabilityState,
		Title: f.CVETitle, Description: riskTruncateRunes(f.CVEDescription, 1200),
		Vendor: f.Vendor, Product: f.Product, Severity: f.Severity, CVSS: f.CVSS, EPSS: f.EPSS,
		KEV: f.KEV, KEVDueAt: f.KEVDueAt, CPEs: sortedCopy(f.CPEs),
		Kind: f.Kind, Plane: f.Plane, Archived: f.Archived, URL: f.AssetURL, IP: f.AssetIP, Port: f.AssetPort,
		ServiceProduct: f.ServiceProduct, ServiceVersion: f.ServiceVersion,
		ServiceCPE: sortedCopy(f.ServiceCPE), Technologies: sortedCopy(f.Technologies),
		WebServer: f.WebServer, AppName: f.AppName, ServiceName: f.ServiceName,
		Findings: findings, Evidence: evidenceItems,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte("risk-review-facts:v1|"), raw...))
	return hex.EncodeToString(sum[:])
}

type riskFactQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func loadRiskReviewFacts(ctx context.Context, q riskFactQuerier, matchIDs []int64) ([]RiskReviewFacts, error) {
	if len(matchIDs) == 0 {
		return []RiskReviewFacts{}, nil
	}
	rows, err := q.QueryContext(ctx, `
SELECT m.id, m.cve_id, m.asset_ref_id, COALESCE(sc.company_id, 0), m.active,
       COALESCE(array_to_json(m.match_reasons)::text, '[]'), m.matcher_version,
       m.evidence_level, m.exploitability_state, m.triage_state, COALESCE(m.triage_source, ''), m.revision,
       r.plane, r.kind, r.archived_at IS NOT NULL, r.display_name,
       c.title, c.description, c.vendor, c.product, c.severity, c.cvss, c.epss,
       c.kev_added_at IS NOT NULL, COALESCE(c.kev_due_at::text, ''), COALESCE(array_to_json(c.cpes)::text, '[]'),
       COALESCE(a.url, ''), COALESCE(a.ip, ''), COALESCE(a.port, 0),
       COALESCE(a.service_product, ''), COALESCE(a.service_version, ''),
       COALESCE(array_to_json(a.service_cpe)::text, '[]'),
       COALESCE(array_to_json(a.technologies)::text, '[]'),
       COALESCE(a.web_server, ''), COALESCE(a.app_name, ''), COALESCE(a.service_name, ''),
       COALESCE(m.review_facts_digest, ''),
       COALESCE(to_char(m.review_facts_synced_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')
FROM risk_intel_matches m
JOIN risk_intel_cves c ON c.cve_id = m.cve_id
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
LEFT JOIN assets a ON r.plane = 'external' AND a.id = r.local_id
WHERE m.id = ANY($1::bigint[])
ORDER BY m.id`, int64Array(matchIDs))
	if err != nil {
		return nil, err
	}
	facts := make([]RiskReviewFacts, 0, len(matchIDs))
	byID := make(map[int64]int, len(matchIDs))
	refs := make([]int64, 0, len(matchIDs))
	seenRef := map[int64]bool{}
	for rows.Next() {
		var f RiskReviewFacts
		var reasons, cpes, assetCPE, tech string
		if err := rows.Scan(&f.MatchID, &f.CVEID, &f.AssetRefID, &f.CompanyID, &f.Active,
			&reasons, &f.MatcherVersion, &f.EvidenceLevel, &f.ExploitabilityState,
			&f.TriageState, &f.TriageSource, &f.Revision,
			&f.Plane, &f.Kind, &f.Archived, &f.DisplayName,
			&f.CVETitle, &f.CVEDescription, &f.Vendor, &f.Product, &f.Severity, &f.CVSS, &f.EPSS,
			&f.KEV, &f.KEVDueAt, &cpes,
			&f.AssetURL, &f.AssetIP, &f.AssetPort, &f.ServiceProduct, &f.ServiceVersion,
			&assetCPE, &tech, &f.WebServer, &f.AppName, &f.ServiceName,
			&f.StoredDigest, &f.SyncedAt); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(reasons), &f.MatchReasons)
		_ = json.Unmarshal([]byte(cpes), &f.CPEs)
		_ = json.Unmarshal([]byte(assetCPE), &f.ServiceCPE)
		_ = json.Unmarshal([]byte(tech), &f.Technologies)
		f.LinkedFindings = []RiskReviewFindingFact{}
		f.RecentEvidence = []RiskReviewEvidenceFact{}
		byID[f.MatchID] = len(facts)
		facts = append(facts, f)
		if !seenRef[f.AssetRefID] {
			seenRef[f.AssetRefID] = true
			refs = append(refs, f.AssetRefID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return facts, nil
	}

	findingRows, err := q.QueryContext(ctx, `
SELECT l.match_id, f.id, COALESCE(f.status, ''), COALESCE(f.severity, ''),
       COALESCE((SELECT m.case_id FROM finding_case_members m JOIN finding_cases c ON c.id = m.case_id
                  WHERE m.finding_id = f.id AND c.state = 'active' LIMIT 1), 0)
FROM risk_intel_finding_links l
JOIN findings f ON f.id = l.finding_id
WHERE l.match_id = ANY($1::bigint[])
ORDER BY l.match_id, f.id`, int64Array(matchIDs))
	if err != nil {
		return nil, err
	}
	type linkedFindingRow struct {
		matchID, findingID, caseID int64
		status, severity           string
	}
	linkedByMatch := map[int64][]linkedFindingRow{}
	for findingRows.Next() {
		var row linkedFindingRow
		if err := findingRows.Scan(&row.matchID, &row.findingID, &row.status, &row.severity, &row.caseID); err != nil {
			findingRows.Close()
			return nil, err
		}
		linkedByMatch[row.matchID] = append(linkedByMatch[row.matchID], row)
	}
	findingRows.Close()
	if err := findingRows.Err(); err != nil {
		return nil, err
	}
	// Fold linked observations into one fact per current issue (case:<id>) or
	// standalone finding (finding:<id>): two findings of the same active case
	// are one problem, not two.
	for matchID, items := range linkedByMatch {
		idx, ok := byID[matchID]
		if !ok {
			continue
		}
		groups := map[string][]linkedFindingRow{}
		var keys []string
		for _, it := range items {
			key := fmt.Sprintf("finding:%d", it.findingID)
			if it.caseID > 0 {
				key = fmt.Sprintf("case:%d", it.caseID)
			}
			if _, exists := groups[key]; !exists {
				keys = append(keys, key)
			}
			groups[key] = append(groups[key], it)
		}
		sort.Strings(keys)
		for _, key := range keys {
			group := groups[key]
			rep := group[0]
			ids := make([]int64, 0, len(group))
			for _, g := range group {
				ids = append(ids, g.findingID)
				if severityRank(g.severity) > severityRank(rep.severity) ||
					(severityRank(g.severity) == severityRank(rep.severity) && g.findingID < rep.findingID) {
					rep = g
				}
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			facts[idx].LinkedFindings = append(facts[idx].LinkedFindings, RiskReviewFindingFact{
				ID: rep.findingID, Status: rep.status, Severity: rep.severity, IssueKey: key, FindingIDs: ids,
			})
		}
	}

	evidenceByRef := map[int64][]RiskReviewEvidenceFact{}
	obsRows, err := q.QueryContext(ctx, `
SELECT asset_ref_id, id, COALESCE(NULLIF(evidence->>'summary', ''), NULLIF(evidence->>'outcome', ''), method)
FROM (
    SELECT o.asset_ref_id, o.id, o.method, o.evidence, o.last_seen,
           ROW_NUMBER() OVER (PARTITION BY o.asset_ref_id ORDER BY o.last_seen DESC, o.id DESC) AS rn
    FROM asset_observations o
    WHERE o.asset_ref_id = ANY($1::bigint[])
) ranked
WHERE rn <= 10
ORDER BY asset_ref_id, id`, int64Array(refs))
	if err != nil {
		return nil, err
	}
	for obsRows.Next() {
		var refID int64
		var item RiskReviewEvidenceFact
		if err := obsRows.Scan(&refID, &item.ID, &item.Conclusion); err != nil {
			obsRows.Close()
			return nil, err
		}
		item.Kind = "observation"
		evidenceByRef[refID] = append(evidenceByRef[refID], item)
	}
	obsRows.Close()
	if err := obsRows.Err(); err != nil {
		return nil, err
	}

	retestRows, err := q.QueryContext(ctx, `
SELECT l.match_id, rt.id, COALESCE(NULLIF(rt.verdict, ''), NULLIF(rt.summary, ''), '')
FROM risk_intel_finding_links l
JOIN finding_retests rt ON rt.finding_id = l.finding_id
WHERE l.match_id = ANY($1::bigint[]) AND rt.status = 'completed'
ORDER BY l.match_id, rt.id`, int64Array(matchIDs))
	if err != nil {
		return nil, err
	}
	for retestRows.Next() {
		var matchID int64
		var item RiskReviewEvidenceFact
		if err := retestRows.Scan(&matchID, &item.ID, &item.Conclusion); err != nil {
			retestRows.Close()
			return nil, err
		}
		item.Kind = "retest"
		if idx, ok := byID[matchID]; ok {
			facts[idx].RecentEvidence = append(facts[idx].RecentEvidence, item)
		}
	}
	retestRows.Close()
	if err := retestRows.Err(); err != nil {
		return nil, err
	}
	for i := range facts {
		facts[i].RecentEvidence = append(facts[i].RecentEvidence, evidenceByRef[facts[i].AssetRefID]...)
	}
	return facts, nil
}

// RiskReviewFacts loads the canonical fact snapshot for the given matches.
func (s *RiskCalendarStore) RiskReviewFacts(ctx context.Context, matchIDs []int64) ([]RiskReviewFacts, error) {
	return loadRiskReviewFacts(ctx, s.db, matchIDs)
}

// ListActiveRiskReviewMatchIDs pages active matches for the sweep.
func (s *RiskCalendarStore) ListActiveRiskReviewMatchIDs(ctx context.Context, afterID int64, limit int) ([]int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id FROM risk_intel_matches
WHERE active AND id > $1
ORDER BY id
LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListRiskReviewMatchIDsForRun resolves a mode='pending' run to concrete active
// match ids in the requested company (0 = all companies).
func (s *RiskCalendarStore) ListRiskReviewMatchIDsForRun(ctx context.Context, companyID int64, limit int) ([]int64, error) {
	if limit <= 0 || limit > RiskReviewMaxIDsPerRun {
		limit = RiskReviewMaxIDsPerRun
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT m.id
FROM risk_intel_matches m
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.active AND m.triage_state = 'pending_review'
  AND ($1 = 0 OR (sc.kind = 'company' AND sc.company_id = $1))
ORDER BY m.id
LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// UpdateRiskReviewFactsSnapshot persists the current fact digest.
func (s *RiskCalendarStore) UpdateRiskReviewFactsSnapshot(ctx context.Context, matchID int64, digest string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_intel_matches
SET review_facts_digest = $1, review_facts_synced_at = now()
WHERE id = $2`, digest, matchID)
	return err
}

func validRiskReviewVerdict(v string) bool {
	switch v {
	case "likely_affected", "needs_verification", "likely_not_applicable", "already_covered":
		return true
	}
	return false
}

func validRiskReviewAction(a string) bool {
	switch a {
	case "verify", "close", "ignore", "link_finding", "none":
		return true
	}
	return false
}

func validRiskReviewConfidence(c string) bool {
	return c == "low" || c == "medium" || c == "high"
}

const riskReviewSuggestionSelect = `
SELECT id, match_id, cve_id, asset_ref_id, match_revision, facts_digest, source,
       rule_id, ruleset_version, prompt_version, COALESCE(model_profile_id, 0),
       verdict, confidence, recommended_action, reason_code, reason,
       missing_evidence::text, citations::text, COALESCE(verification_plan::text, ''),
       status, COALESCE(decided_by, 0),
       COALESCE(to_char(decided_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
       to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
FROM risk_review_suggestions`

func scanRiskReviewSuggestion(scanner interface{ Scan(dest ...any) error }, snapshotDigest string) (*RiskReviewSuggestion, error) {
	var out RiskReviewSuggestion
	var modelProfileID, decidedBy int64
	var missing, citations, plan string
	if err := scanner.Scan(&out.ID, &out.MatchID, &out.CVEID, &out.AssetRefID, &out.MatchRevision,
		&out.FactsDigest, &out.Source, &out.RuleID, &out.RulesetVersion, &out.PromptVersion,
		&modelProfileID, &out.Verdict, &out.Confidence, &out.RecommendedAction, &out.ReasonCode,
		&out.Reason, &missing, &citations, &plan, &out.Status, &decidedBy, &out.DecidedAt, &out.CreatedAt); err != nil {
		return nil, err
	}
	if modelProfileID > 0 {
		v := modelProfileID
		out.ModelProfileID = &v
	}
	if decidedBy > 0 {
		v := decidedBy
		out.DecidedBy = &v
	}
	out.MissingEvidence = []string{}
	out.Citations = []RiskReviewCitation{}
	_ = json.Unmarshal([]byte(missing), &out.MissingEvidence)
	_ = json.Unmarshal([]byte(citations), &out.Citations)
	if out.MissingEvidence == nil {
		out.MissingEvidence = []string{}
	}
	if out.Citations == nil {
		out.Citations = []RiskReviewCitation{}
	}
	if strings.TrimSpace(plan) != "" && strings.TrimSpace(plan) != "null" {
		var p RiskReviewVerificationPlan
		if err := json.Unmarshal([]byte(plan), &p); err == nil && (p.Goal != "" || len(p.Checks) > 0) {
			out.VerificationPlan = &p
		}
	}
	out.Stale = snapshotDigest == "" || out.FactsDigest != snapshotDigest
	if out.Source == RiskReviewSourceAI {
		out.Outdated = out.PromptVersion != RiskReviewPromptVersion
	} else {
		out.Outdated = out.RulesetVersion != RiskReviewRulesetVersion
	}
	return &out, nil
}

// ListRiskReviewSuggestions returns every suggestion for a match, active first.
func (s *RiskCalendarStore) ListRiskReviewSuggestions(ctx context.Context, matchID int64, snapshotDigest string) ([]RiskReviewSuggestion, error) {
	rows, err := s.db.QueryContext(ctx, riskReviewSuggestionSelect+`
WHERE match_id = $1
ORDER BY CASE status WHEN 'active' THEN 0 ELSE 1 END, created_at DESC, id DESC`, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiskReviewSuggestion{}
	for rows.Next() {
		item, err := scanRiskReviewSuggestion(rows, snapshotDigest)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// SaveRiskReviewSuggestion replaces the active suggestion of the same source
// under a match row lock. It never touches the triage/evidence axes.
func (s *RiskCalendarStore) SaveRiskReviewSuggestion(ctx context.Context, in RiskReviewSuggestionInput) (*RiskReviewSuggestion, error) {
	in.FactsDigest = strings.TrimSpace(in.FactsDigest)
	in.RuleID = strings.TrimSpace(in.RuleID)
	in.RulesetVersion = strings.TrimSpace(in.RulesetVersion)
	in.PromptVersion = strings.TrimSpace(in.PromptVersion)
	in.ReasonCode = strings.TrimSpace(in.ReasonCode)
	in.Reason = strings.TrimSpace(in.Reason)
	if in.MatchID <= 0 || in.FactsDigest == "" || !validRiskReviewVerdict(in.Verdict) ||
		!validRiskReviewAction(in.RecommendedAction) || !validRiskReviewConfidence(in.Confidence) {
		return nil, ErrRiskReviewInvalidInput
	}
	switch in.Source {
	case RiskReviewSourceRule:
		if in.RuleID == "" || in.RulesetVersion == "" || in.ReasonCode == "" || in.PromptVersion != "" {
			return nil, ErrRiskReviewInvalidInput
		}
		in.ModelProfileID = nil
	case RiskReviewSourceAI:
		if in.PromptVersion == "" || in.Reason == "" || in.RuleID != "" || in.RulesetVersion != "" || in.ReasonCode != "" {
			return nil, ErrRiskReviewInvalidInput
		}
	default:
		return nil, ErrRiskReviewInvalidInput
	}
	if in.MissingEvidence == nil {
		in.MissingEvidence = []string{}
	}
	if in.Citations == nil {
		in.Citations = []RiskReviewCitation{}
	}
	missingRaw, err := json.Marshal(in.MissingEvidence)
	if err != nil {
		return nil, err
	}
	citationsRaw, err := json.Marshal(in.Citations)
	if err != nil {
		return nil, err
	}
	var planRaw any
	if in.VerificationPlan != nil {
		raw, err := json.Marshal(in.VerificationPlan)
		if err != nil {
			return nil, err
		}
		planRaw = string(raw)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var matchRevision int64
	var cveID string
	var assetRefID int64
	var active bool
	err = tx.QueryRowContext(ctx, `
SELECT cve_id, asset_ref_id, revision, active FROM risk_intel_matches WHERE id = $1 FOR UPDATE`, in.MatchID).
		Scan(&cveID, &assetRefID, &matchRevision, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskMatchNotFound
	}
	if err != nil {
		return nil, err
	}
	if in.MatchRevision <= 0 {
		in.MatchRevision = matchRevision
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_review_suggestions SET status = 'superseded'
WHERE match_id = $1 AND source = $2 AND status = 'active'`, in.MatchID, in.Source); err != nil {
		return nil, err
	}
	var id int64
	var createdAt string
	if err := tx.QueryRowContext(ctx, `
INSERT INTO risk_review_suggestions
    (match_id, cve_id, asset_ref_id, match_revision, facts_digest, source, rule_id,
     ruleset_version, prompt_version, model_profile_id, verdict, confidence,
     recommended_action, reason_code, reason, missing_evidence, citations, verification_plan)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,$17::jsonb,$18::jsonb)
RETURNING id, to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		in.MatchID, cveID, assetRefID, in.MatchRevision, in.FactsDigest, in.Source, in.RuleID,
		in.RulesetVersion, in.PromptVersion, in.ModelProfileID, in.Verdict, in.Confidence,
		in.RecommendedAction, in.ReasonCode, in.Reason, string(missingRaw), string(citationsRaw), planRaw).
		Scan(&id, &createdAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &RiskReviewSuggestion{
		ID: id, MatchID: in.MatchID, CVEID: cveID, AssetRefID: assetRefID,
		MatchRevision: in.MatchRevision, FactsDigest: in.FactsDigest, Source: in.Source,
		RuleID: in.RuleID, RulesetVersion: in.RulesetVersion, PromptVersion: in.PromptVersion,
		ModelProfileID: in.ModelProfileID, Verdict: in.Verdict, Confidence: in.Confidence,
		RecommendedAction: in.RecommendedAction, ReasonCode: in.ReasonCode, Reason: in.Reason,
		MissingEvidence: in.MissingEvidence, Citations: in.Citations, VerificationPlan: in.VerificationPlan,
		Status: "active", CreatedAt: createdAt,
		Outdated: (in.Source == RiskReviewSourceAI && in.PromptVersion != RiskReviewPromptVersion) ||
			(in.Source == RiskReviewSourceRule && in.RulesetVersion != RiskReviewRulesetVersion),
	}, nil
}

// LatestRiskReviewDigests returns the newest digest per source for each match
// in any status. The AI worker uses it to skip unchanged facts.
func (s *RiskCalendarStore) LatestRiskReviewDigests(ctx context.Context, matchIDs []int64) (map[int64]map[string]string, error) {
	out := map[int64]map[string]string{}
	if len(matchIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT ON (match_id, source) match_id, source, facts_digest
FROM risk_review_suggestions
WHERE match_id = ANY($1::bigint[])
ORDER BY match_id, source, created_at DESC, id DESC`, int64Array(matchIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var matchID int64
		var source, digest string
		if err := rows.Scan(&matchID, &source, &digest); err != nil {
			return nil, err
		}
		if out[matchID] == nil {
			out[matchID] = map[string]string{}
		}
		out[matchID][source] = digest
	}
	return out, rows.Err()
}

// ActiveRiskReviewRuleSuggestions returns the active rule suggestion per match.
func (s *RiskCalendarStore) ActiveRiskReviewRuleSuggestions(ctx context.Context, matchIDs []int64) (map[int64]RiskReviewSuggestion, error) {
	out := map[int64]RiskReviewSuggestion{}
	if len(matchIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, riskReviewSuggestionSelect+`
WHERE match_id = ANY($1::bigint[]) AND source = 'rule' AND status = 'active'`, int64Array(matchIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanRiskReviewSuggestion(rows, "")
		if err != nil {
			return nil, err
		}
		out[item.MatchID] = *item
	}
	return out, rows.Err()
}

// ActiveRiskReviewOutdatedAIMatches reports matches whose active AI suggestion
// was produced by an older prompt version.
func (s *RiskCalendarStore) ActiveRiskReviewOutdatedAIMatches(ctx context.Context, matchIDs []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(matchIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT match_id FROM risk_review_suggestions
WHERE match_id = ANY($1::bigint[]) AND source = 'ai' AND status = 'active' AND prompt_version <> $2`,
		int64Array(matchIDs), RiskReviewPromptVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *RiskCalendarStore) attachRiskReviewBriefs(ctx context.Context, items []RiskIntelQueueItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	index := make(map[int64]int, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
		index[items[i].ID] = i
	}
	rows, err := s.db.QueryContext(ctx, riskReviewSuggestionSelect+`
WHERE match_id = ANY($1::bigint[]) AND status = 'active'
ORDER BY match_id, CASE source WHEN 'ai' THEN 0 ELSE 1 END, created_at DESC, id DESC`, int64Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	perMatch := map[int64][]RiskReviewSuggestion{}
	for rows.Next() {
		item, err := scanRiskReviewSuggestion(rows, "")
		if err != nil {
			return err
		}
		perMatch[item.MatchID] = append(perMatch[item.MatchID], *item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for matchID, list := range perMatch {
		pos, ok := index[matchID]
		if !ok {
			continue
		}
		snapshot := items[pos].ReviewDigest
		var ruleBrief *RiskReviewBrief
		var effective *RiskReviewBrief
		for i := range list {
			s := list[i]
			stale := snapshot == "" || s.FactsDigest != snapshot
			brief := RiskReviewBrief{
				SuggestionID: s.ID, Source: s.Source, Verdict: s.Verdict, Confidence: s.Confidence,
				RecommendedAction: s.RecommendedAction, Status: s.Status, Stale: stale, Outdated: s.Outdated,
			}
			if s.Source == RiskReviewSourceRule && ruleBrief == nil {
				b := brief
				ruleBrief = &b
			}
			if stale || effective != nil {
				continue
			}
			if s.Source == RiskReviewSourceAI {
				b := brief
				effective = &b
			} else if effective == nil {
				// Rule candidate; only used if no fresh AI suggestion exists.
				b := brief
				effective = &b
			}
		}
		// If a fresh AI suggestion existed it sorted first and won. If only a
		// fresh rule exists it won above. A stale AI suggestion is skipped.
		items[pos].Review = effective
		items[pos].RuleReview = ruleBrief
	}
	return nil
}

type RiskReviewAcceptResult struct {
	Match        *RiskIntelQueueItem   `json:"match"`
	Suggestion   *RiskReviewSuggestion `json:"suggestion"`
	Transitioned bool                  `json:"transitioned"`
}

// AcceptRiskReviewSuggestion is the only path from a suggestion to a triage
// state change. It always acts as the current user and never changes evidence.
func (s *RiskCalendarStore) AcceptRiskReviewSuggestion(ctx context.Context, matchID, suggestionID, expectedRevision int64, state, reason string, actorUserID *int64) (*RiskReviewAcceptResult, error) {
	state = strings.TrimSpace(state)
	reason = strings.TrimSpace(reason)
	if !validRiskTriageState(state) {
		return nil, ErrRiskInvalidTransition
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
	var suggestion RiskReviewSuggestion
	var modelProfileID, decidedBy int64
	var missing, citations, plan string
	err = tx.QueryRowContext(ctx, riskReviewSuggestionSelect+` WHERE id = $1 FOR UPDATE`, suggestionID).
		Scan(&suggestion.ID, &suggestion.MatchID, &suggestion.CVEID, &suggestion.AssetRefID,
			&suggestion.MatchRevision, &suggestion.FactsDigest, &suggestion.Source,
			&suggestion.RuleID, &suggestion.RulesetVersion, &suggestion.PromptVersion,
			&modelProfileID, &suggestion.Verdict, &suggestion.Confidence, &suggestion.RecommendedAction,
			&suggestion.ReasonCode, &suggestion.Reason, &missing, &citations, &plan,
			&suggestion.Status, &decidedBy, &suggestion.DecidedAt, &suggestion.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskReviewSuggestionNotFound
	}
	if err != nil {
		return nil, err
	}
	if suggestion.MatchID != matchID {
		return nil, ErrRiskReviewSuggestionMismatch
	}
	if suggestion.Status != "active" {
		return nil, ErrRiskReviewSuggestionState
	}
	facts, err := loadRiskReviewFacts(ctx, tx, []int64{matchID})
	if err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return nil, ErrRiskMatchNotFound
	}
	liveDigest := facts[0].Digest()
	if liveDigest != suggestion.FactsDigest {
		if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches SET review_facts_digest = $1, review_facts_synced_at = now() WHERE id = $2`, liveDigest, matchID); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, ErrRiskReviewSuggestionStale
	}
	if current.Revision != expectedRevision {
		return nil, ErrRiskRevisionConflict
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	transitioned := state != current.Triage
	if transitioned {
		if !validRiskTriageTransition(current.Triage, state) {
			return nil, ErrRiskInvalidTransition
		}
		if (state == "ignored" || state == "closed") && reason == "" {
			return nil, fmt.Errorf("%w: a reason is required", ErrRiskInvalidTransition)
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches
SET triage_state = $1, revision = revision + 1, triage_updated_at = now(),
    triage_updated_by = $2, triage_reason = $3, triage_source = 'human',
    triage_rule_id = '', triage_rule_digest = '',
    review_facts_digest = $4, review_facts_synced_at = now()
WHERE id = $5 AND revision = $6`, state, actor, reason, liveDigest, matchID, expectedRevision); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_match_events
    (match_id, cve_id, asset_ref_id, event_kind, from_triage_state, to_triage_state,
     reason, actor_user_id, actor_kind, suggestion_id)
VALUES ($1,$2,$3,'triage',$4,$5,$6,$7,'user',$8)`,
			matchID, current.CVEID, current.AssetRefID, current.Triage, state, reason, actor, suggestionID); err != nil {
			return nil, err
		}
	} else if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches SET review_facts_digest = $1, review_facts_synced_at = now() WHERE id = $2`, liveDigest, matchID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_review_suggestions
SET status = 'accepted', decided_by = $1, decided_at = now()
WHERE id = $2`, actor, suggestionID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, err := s.GetMatch(ctx, matchID)
	if err != nil {
		return nil, err
	}
	suggestion.Status = "accepted"
	suggestion.Stale = false
	return &RiskReviewAcceptResult{Match: &detail.Match, Suggestion: &suggestion, Transitioned: transitioned}, nil
}

// DismissRiskReviewSuggestion marks only the suggestion dismissed.
func (s *RiskCalendarStore) DismissRiskReviewSuggestion(ctx context.Context, matchID, suggestionID int64, actorUserID *int64, reason string) (*RiskReviewSuggestion, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var owner int64
	var status string
	err = tx.QueryRowContext(ctx, `SELECT match_id, status FROM risk_review_suggestions WHERE id = $1 FOR UPDATE`, suggestionID).Scan(&owner, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRiskReviewSuggestionNotFound
	}
	if err != nil {
		return nil, err
	}
	if owner != matchID {
		return nil, ErrRiskReviewSuggestionMismatch
	}
	if status != "active" {
		return nil, ErrRiskReviewSuggestionState
	}
	var actor any
	if actorUserID != nil && *actorUserID > 0 {
		actor = *actorUserID
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_review_suggestions SET status = 'dismissed', decided_by = $1, decided_at = now()
WHERE id = $2`, actor, suggestionID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &RiskReviewSuggestion{ID: suggestionID, MatchID: matchID, Status: "dismissed"}, nil
}

// ApplyRiskReviewRuleAutoClose applies a whitelisted deterministic rule
// auto-close. It only closes pending_review rows that no human has touched.
func (s *RiskCalendarStore) ApplyRiskReviewRuleAutoClose(ctx context.Context, matchID, suggestionID int64, ruleID, digest string) (bool, error) {
	ruleID = strings.TrimSpace(ruleID)
	digest = strings.TrimSpace(digest)
	if (ruleID != "linked_finding_resolved" && ruleID != "linked_finding_open") || digest == "" || suggestionID <= 0 {
		return false, ErrRiskReviewInvalidInput
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var suggestionMatchID int64
	var suggestionSource, suggestionRule, suggestionDigest, suggestionStatus string
	err = tx.QueryRowContext(ctx, `
SELECT match_id, source, rule_id, facts_digest, status
FROM risk_review_suggestions WHERE id = $1 FOR UPDATE`, suggestionID).
		Scan(&suggestionMatchID, &suggestionSource, &suggestionRule, &suggestionDigest, &suggestionStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrRiskReviewSuggestionNotFound
	}
	if err != nil {
		return false, err
	}
	if suggestionMatchID != matchID {
		return false, ErrRiskReviewSuggestionMismatch
	}
	if suggestionStatus != "active" {
		return false, ErrRiskReviewSuggestionState
	}
	if suggestionSource != RiskReviewSourceRule || suggestionRule != ruleID || suggestionDigest != digest {
		return false, ErrRiskReviewInvalidInput
	}
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return false, err
	}
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(triage_source, '') FROM risk_intel_matches WHERE id = $1`, matchID).Scan(&source); err != nil {
		return false, err
	}
	if current.Triage != "pending_review" || source != "" {
		return false, nil
	}
	reason := fmt.Sprintf("rule_auto_apply:%s:%s", ruleID, digest)
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches
SET triage_state = 'closed', revision = revision + 1, triage_updated_at = now(),
    triage_updated_by = NULL, triage_reason = $1, triage_source = 'rule',
    triage_rule_id = $2, triage_rule_digest = $3
WHERE id = $4 AND revision = $5`, reason, ruleID, digest, matchID, current.Revision); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_match_events
    (match_id, cve_id, asset_ref_id, event_kind, from_triage_state, to_triage_state,
     reason, actor_user_id, actor_kind, suggestion_id)
VALUES ($1,$2,$3,'triage','pending_review','closed',$4,NULL,'rule',$5)`,
		matchID, current.CVEID, current.AssetRefID, reason, suggestionID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// ReopenRiskReviewRuleAutoClose either refreshes the provenance digest when the
// auto-close rule still applies, or reopens the match to pending_review when it
// no longer applies.
func (s *RiskCalendarStore) ReopenRiskReviewRuleAutoClose(ctx context.Context, matchID int64, stillApplies bool, digest string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	current, err := scanRiskMatchState(tx, matchID)
	if err != nil {
		return false, err
	}
	var source, ruleID string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(triage_source, ''), COALESCE(triage_rule_id, '') FROM risk_intel_matches WHERE id = $1`, matchID).Scan(&source, &ruleID); err != nil {
		return false, err
	}
	if source != "rule" || current.Triage != "closed" {
		return false, nil
	}
	if stillApplies {
		if digest == "" {
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE risk_intel_matches SET triage_rule_digest = $1 WHERE id = $2`, digest, matchID); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches
SET triage_state = 'pending_review', revision = revision + 1, triage_updated_at = now(),
    triage_updated_by = NULL, triage_reason = 'rule_auto_reopen',
    triage_source = '', triage_rule_id = '', triage_rule_digest = ''
WHERE id = $1`, matchID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_match_events
    (match_id, cve_id, asset_ref_id, event_kind, from_triage_state, to_triage_state,
     reason, actor_user_id, actor_kind)
VALUES ($1,$2,$3,'triage','closed','pending_review','rule_auto_reopen',NULL,'rule')`,
		matchID, current.CVEID, current.AssetRefID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// RiskReviewSummary is the aggregate payload for GET /review/summary.
type RiskReviewSummary struct {
	VerdictCounts       map[string]int       `json:"verdict_counts"`
	MatchStrengthCounts map[string]int       `json:"match_strength_counts"`
	Stale               int                  `json:"stale"`
	Outdated            int                  `json:"outdated"`
	Active              int                  `json:"active"`
	Runs                []RiskReviewRun      `json:"recent_runs"`
	BudgetUsed          int                  `json:"budget_used"`
	RecentErrors        []string             `json:"recent_errors"`
	Metrics             RiskReviewMetrics    `json:"metrics"`
	VerificationGate    RiskVerificationGate `json:"verification_gate"`
}

// RiskReviewSummary computes counts from the snapshot without N+1 queries.
func (s *RiskCalendarStore) RiskReviewSummary(ctx context.Context, companyID int64) (*RiskReviewSummary, error) {
	out := &RiskReviewSummary{VerdictCounts: map[string]int{}, MatchStrengthCounts: map[string]int{}, Runs: []RiskReviewRun{}, RecentErrors: []string{}}
	companyCond := ""
	args := []any{}
	if companyID > 0 {
		companyCond = " AND sc.kind = 'company' AND sc.company_id = $1"
		args = append(args, companyID)
	}
	rows, err := s.db.QueryContext(ctx, `
WITH fresh AS (
    SELECT DISTINCT ON (s.match_id) s.match_id, s.verdict
    FROM risk_review_suggestions s
    JOIN risk_intel_matches m ON m.id = s.match_id
    JOIN asset_refs r ON r.id = m.asset_ref_id
    JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
    WHERE m.active AND s.status = 'active'
      AND m.review_facts_digest <> '' AND s.facts_digest = m.review_facts_digest`+companyCond+`
    ORDER BY s.match_id, CASE s.source WHEN 'ai' THEN 0 ELSE 1 END, s.created_at DESC, s.id DESC
)
SELECT verdict, COUNT(*) FROM fresh GROUP BY verdict`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var verdict string
		var count int
		if err := rows.Scan(&verdict, &count); err != nil {
			rows.Close()
			return nil, err
		}
		out.VerdictCounts[verdict] = count
		out.Active += count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_review_suggestions s
JOIN risk_intel_matches m ON m.id = s.match_id
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.active AND s.status = 'active'
  AND (m.review_facts_digest = '' OR s.facts_digest <> m.review_facts_digest)`+companyCond, args...).Scan(&out.Stale); err != nil {
		return nil, err
	}
	outdatedCond := ""
	outdatedArgs := []any{RiskReviewRulesetVersion, RiskReviewPromptVersion}
	if companyID > 0 {
		outdatedCond = " AND sc.kind = 'company' AND sc.company_id = $3"
		outdatedArgs = append(outdatedArgs, companyID)
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM risk_review_suggestions s
JOIN risk_intel_matches m ON m.id = s.match_id
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.active AND s.status = 'active'
  AND m.review_facts_digest <> '' AND s.facts_digest = m.review_facts_digest
  AND ((s.source = 'rule' AND s.ruleset_version <> $1) OR (s.source = 'ai' AND s.prompt_version <> $2))`+outdatedCond,
		outdatedArgs...).Scan(&out.Outdated); err != nil {
		return nil, err
	}
	strengthRows, err := s.db.QueryContext(ctx, `
SELECT `+riskMatchStrengthSQL("m")+` AS strength, COUNT(*)
FROM risk_intel_matches m
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes sc ON sc.id = r.owner_scope_id
WHERE m.active`+companyCond+` GROUP BY 1`, args...)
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
		out.MatchStrengthCounts[strength] = count
	}
	strengthRows.Close()
	if err := strengthRows.Err(); err != nil {
		return nil, err
	}
	runs, err := s.ListRiskReviewRuns(ctx, companyID, 5)
	if err != nil {
		return nil, err
	}
	out.Runs = runs
	if err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(calls_used), 0) FROM risk_review_daily_usage
WHERE day = (now() AT TIME ZONE 'UTC')::date AND company_id = 0`).Scan(&out.BudgetUsed); err != nil {
		return nil, err
	}
	metrics, err := s.riskReviewMetrics(ctx, companyID)
	if err != nil {
		return nil, err
	}
	out.Metrics = metrics
	gate, err := s.RiskVerificationGate(ctx, companyID)
	if err != nil {
		return nil, err
	}
	out.VerificationGate = *gate
	return out, nil
}
