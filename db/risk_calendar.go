package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// RiskIntelAsset is the fingerprint slice used to match CVEs to assets.
type RiskIntelAsset struct {
	ID          int64
	RefID       int64
	CompanyID   int64
	Product     string
	Version     string
	CPEs        []string
	Tech        []string
	AppName     string
	WebServer   string
	ServiceName string
}

// RiskIntelMatch is one computed advisory match between a CVE and an external
// asset reference. Reasons are stable codes, not display text.
type RiskIntelMatch struct {
	AssetRefID int64
	AssetID    int64
	CompanyID  int64
	Reasons    []string
}

// RiskCVEWrite is the upsert payload for one CVE.
type RiskCVEWrite struct {
	CVEID         string
	Title         string
	Description   string
	Vendor        string
	Product       string
	Severity      string
	CVSS          float64
	DisclosedAt   string
	KEVAddedAt    string
	KEVDueAt      string
	RansomwareUse string
	CPEs          []string
	MatchRules    *RiskMatchRuleSet
	Source        string
}

type RiskCalendarDay struct {
	Date     string `json:"date"`
	Intel    int    `json:"intel"`
	KEV      int    `json:"kev"`
	Affected int    `json:"affected"`
	Findings int    `json:"findings"`
}

type RiskCalendarAsset struct {
	ID           int64    `json:"id"`
	RefID        int64    `json:"ref_id,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Name         string   `json:"name"`
	URL          string   `json:"url,omitempty"`
	IP           string   `json:"ip,omitempty"`
	Port         *int     `json:"port,omitempty"`
	ServiceName  string   `json:"service_name,omitempty"`
	StatusCode   *int     `json:"status_code,omitempty"`
	PageTitle    string   `json:"page_title,omitempty"`
	CompanyID    int64    `json:"company_id"`
	CompanyName  string   `json:"company_name"`
	MatchReasons []string `json:"match_reasons,omitempty"`
}

type RiskCalendarAssetRef struct {
	RefID      int64  `json:"ref_id"`
	Plane      string `json:"plane"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	OwnerScope string `json:"owner_scope,omitempty"`
}

type RiskCalendarEvent struct {
	CVEID          string              `json:"cve_id"`
	Kind           string              `json:"kind"`
	Title          string              `json:"title"`
	Vendor         string              `json:"vendor"`
	Product        string              `json:"product"`
	Severity       string              `json:"severity"`
	CVSS           float64             `json:"cvss"`
	EPSS           *float64            `json:"epss"`
	EPSSPercentile *float64            `json:"epss_percentile"`
	EPSCheckedAt   string              `json:"epss_checked_at"`
	Matched        bool                `json:"matched"`
	MatchReasons   []string            `json:"match_reasons"`
	Priority       string              `json:"priority"`
	DateRoles      []string            `json:"date_roles"`
	DisclosedAt    string              `json:"disclosed_at"`
	KEVAddedAt     string              `json:"kev_added_at"`
	KEVDueAt       string              `json:"kev_due_at"`
	AffectedAssets int                 `json:"affected_assets"`
	Assets         []RiskCalendarAsset `json:"assets"`
}

type RiskCalendarFinding struct {
	ID        int64                  `json:"id"`
	Name      string                 `json:"name"`
	VulnClass string                 `json:"vulnclass"`
	Severity  string                 `json:"severity"`
	Status    string                 `json:"status"`
	TaskID    int64                  `json:"task_id"`
	CreatedAt string                 `json:"created_at"`
	Assets    []RiskCalendarAsset    `json:"assets"`
	AssetRefs []RiskCalendarAssetRef `json:"asset_refs,omitempty"`
}

type RiskCalendarUpcoming struct {
	Date     string `json:"date"`
	KEV      int    `json:"kev"`
	Affected int    `json:"affected"`
}

type RiskCalendarTotals struct {
	Intel    int `json:"intel"`
	KEV      int `json:"kev"`
	Affected int `json:"affected"`
	Findings int `json:"findings"`
}

type RiskCalendarSync struct {
	LastSyncAt string                            `json:"last_sync_at"`
	LastError  string                            `json:"last_error"`
	Sources    map[string]RiskCalendarSyncSource `json:"sources"`
}

type RiskCalendarSyncSource struct {
	LastSyncAt string `json:"last_sync_at"`
	LastError  string `json:"last_error"`
	Status     string `json:"status"`
}

type RiskCalendarDueSummary struct {
	Count          int `json:"count"`
	AffectedAssets int `json:"affected_assets"`
}

// RiskCVEFingerprint is the minimal payload needed to rematch a stored CVE
// against a changed asset inventory.
type RiskCVEFingerprint struct {
	CVEID             string
	Vendor            string
	Product           string
	CPEs              []string
	MatchRules        RiskMatchRuleSet
	MatchRulesPresent bool
	Source            string
}

type RiskCalendarResponse struct {
	Month          string                 `json:"month"`
	Day            string                 `json:"day"`
	Today          string                 `json:"today"`
	AsOf           string                 `json:"as_of"`
	Timezone       string                 `json:"timezone"`
	DueSoonDays    int                    `json:"due_soon_days"`
	CISADuePassed  RiskCalendarDueSummary `json:"cisa_due_passed"`
	CISADueSoon    RiskCalendarDueSummary `json:"cisa_due_in_7d"`
	Days           []RiskCalendarDay      `json:"days"`
	Distribution   map[string]int         `json:"distribution"`
	Events         []RiskCalendarEvent    `json:"events"`
	Findings       []RiskCalendarFinding  `json:"findings"`
	Upcoming       []RiskCalendarUpcoming `json:"upcoming"`
	Totals         RiskCalendarTotals     `json:"totals"`
	Sync           RiskCalendarSync       `json:"sync"`
	EventTotal     int                    `json:"event_total"`
	EventOffset    int                    `json:"event_offset"`
	EventLimit     int                    `json:"event_limit"`
	EventHasMore   bool                   `json:"event_has_more"`
	FindingTotal   int                    `json:"finding_total"`
	FindingOffset  int                    `json:"finding_offset"`
	FindingLimit   int                    `json:"finding_limit"`
	FindingHasMore bool                   `json:"finding_has_more"`
}

// RiskCalendarStore reads the risk-intel tables and aggregates by day.
type RiskCalendarStore struct{ db *DB }

func (d *DB) RiskCalendar() *RiskCalendarStore { return &RiskCalendarStore{db: d} }

// UpsertRiskCVE merges one CVE from NVD or KEV. Empty fields never erase data
// learned from the other source, and GREATEST keeps the highest known CVSS.
func (s *RiskCalendarStore) UpsertRiskCVE(ctx context.Context, e RiskCVEWrite) error {
	// Feeds occasionally contain malformed byte sequences; PostgreSQL rejects
	// them outright, so normalize every text column at the storage boundary.
	e.CVEID = cleanRiskText(e.CVEID)
	e.Title = cleanRiskText(e.Title)
	e.Description = cleanRiskText(e.Description)
	e.Vendor = cleanRiskText(e.Vendor)
	e.Product = cleanRiskText(e.Product)
	e.Severity = cleanRiskText(e.Severity)
	e.RansomwareUse = cleanRiskText(e.RansomwareUse)
	e.Source = cleanRiskText(e.Source)
	if e.CPEs == nil {
		e.CPEs = []string{}
	}
	for i := range e.CPEs {
		e.CPEs[i] = cleanRiskText(e.CPEs[i])
	}
	cpes, err := json.Marshal(e.CPEs)
	if err != nil {
		return err
	}
	var matchRules any
	if e.MatchRules != nil {
		raw, err := json.Marshal(e.MatchRules)
		if err != nil {
			return err
		}
		matchRules = string(raw)
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO risk_intel_cves
  (cve_id, title, description, vendor, product, severity, cvss,
   disclosed_at, kev_added_at, kev_due_at, ransomware_use, cpes, source, match_rules, updated_at)
VALUES
  ($1, $2, $3, $4, $5, $6, $7,
   NULLIF($8, '')::date, NULLIF($9, '')::date, NULLIF($10, '')::date,
   $11, ARRAY(SELECT jsonb_array_elements_text($12::jsonb)), $13, $14::jsonb, now())
ON CONFLICT (cve_id) DO UPDATE SET
  title = COALESCE(NULLIF(EXCLUDED.title, ''), risk_intel_cves.title),
  description = COALESCE(NULLIF(EXCLUDED.description, ''), risk_intel_cves.description),
  vendor = COALESCE(NULLIF(EXCLUDED.vendor, ''), risk_intel_cves.vendor),
  product = COALESCE(NULLIF(EXCLUDED.product, ''), risk_intel_cves.product),
  severity = COALESCE(NULLIF(EXCLUDED.severity, ''), risk_intel_cves.severity),
  cvss = GREATEST(risk_intel_cves.cvss, EXCLUDED.cvss),
  disclosed_at = COALESCE(risk_intel_cves.disclosed_at, EXCLUDED.disclosed_at),
  kev_added_at = COALESCE(EXCLUDED.kev_added_at, risk_intel_cves.kev_added_at),
  kev_due_at = COALESCE(EXCLUDED.kev_due_at, risk_intel_cves.kev_due_at),
  ransomware_use = COALESCE(NULLIF(EXCLUDED.ransomware_use, ''), risk_intel_cves.ransomware_use),
  cpes = CASE
    WHEN COALESCE(array_length(EXCLUDED.cpes, 1), 0) = 0 THEN risk_intel_cves.cpes
    ELSE ARRAY(SELECT DISTINCT x FROM unnest(risk_intel_cves.cpes || EXCLUDED.cpes) AS x)
  END,
  source = (
    SELECT string_agg(DISTINCT x, ',')
    FROM unnest(string_to_array(risk_intel_cves.source || ',' || EXCLUDED.source, ',')) AS x
    WHERE x <> ''
  ),
  match_rules = CASE
    WHEN $14::jsonb IS NULL THEN risk_intel_cves.match_rules
    ELSE $14::jsonb
  END,
  updated_at = now()`,
		e.CVEID, e.Title, e.Description, e.Vendor, e.Product, e.Severity, e.CVSS,
		e.DisclosedAt, e.KEVAddedAt, e.KEVDueAt, e.RansomwareUse, string(cpes), e.Source, matchRules,
	)
	return err
}

func cleanRiskText(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}

// SetRiskCVEAssets replaces the precomputed asset/company match for one CVE.
func (s *RiskCalendarStore) SetRiskCVEAssets(ctx context.Context, cveID string, assets, companies []int64) error {
	if assets == nil {
		assets = []int64{}
	}
	if companies == nil {
		companies = []int64{}
	}
	ab, _ := json.Marshal(assets)
	cb, _ := json.Marshal(companies)
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_intel_cves
SET matched_assets = ARRAY(SELECT jsonb_array_elements_text($2::jsonb)::bigint),
    matched_companies = ARRAY(SELECT jsonb_array_elements_text($3::jsonb)::bigint),
    updated_at = now()
WHERE cve_id = $1`, cveID, string(ab), string(cb))
	return err
}

// ReplaceRiskCVEMatches atomically replaces the complete active match set for
// one CVE, including the empty set. Previously active rows are retained as
// inactive history so a later triage workflow can distinguish a cleared match
// from one that never existed. The legacy arrays are dual-written for
// compatibility and all reads in V1 use risk_intel_matches.
func (s *RiskCalendarStore) ReplaceRiskCVEMatches(
	ctx context.Context,
	cveID, matcherVersion string,
	matches []RiskIntelMatch,
) error {
	cveID = strings.TrimSpace(cveID)
	matcherVersion = strings.TrimSpace(matcherVersion)
	if cveID == "" || matcherVersion == "" {
		return fmt.Errorf("cve id and matcher version are required")
	}

	type payload struct {
		AssetRefID   int64    `json:"asset_ref_id"`
		AssetID      int64    `json:"asset_id"`
		CompanyID    int64    `json:"company_id"`
		MatchReasons []string `json:"match_reasons"`
	}
	byRef := make(map[int64]payload, len(matches))
	for _, match := range matches {
		if match.AssetRefID <= 0 || match.AssetID <= 0 {
			return fmt.Errorf("invalid asset match for %s", cveID)
		}
		reasons := uniqueSortedStrings(match.Reasons)
		if len(reasons) == 0 {
			return fmt.Errorf("empty match reason for %s asset %d", cveID, match.AssetID)
		}
		if existing, ok := byRef[match.AssetRefID]; ok {
			existing.MatchReasons = uniqueSortedStrings(append(existing.MatchReasons, reasons...))
			byRef[match.AssetRefID] = existing
			continue
		}
		byRef[match.AssetRefID] = payload{
			AssetRefID: match.AssetRefID, AssetID: match.AssetID,
			CompanyID: match.CompanyID, MatchReasons: reasons,
		}
	}
	normalized := make([]payload, 0, len(byRef))
	for _, match := range byRef {
		normalized = append(normalized, match)
	}
	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].AssetRefID < normalized[j].AssetRefID
	})
	raw, err := json.Marshal(normalized)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var locked string
	if err := tx.QueryRowContext(ctx,
		`SELECT cve_id FROM risk_intel_cves WHERE cve_id = $1 FOR UPDATE`, cveID).
		Scan(&locked); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_matches m
SET active = FALSE,
    cleared_at = now(),
    revision = revision + 1
WHERE m.cve_id = $1
  AND m.active
  AND NOT EXISTS (
      SELECT 1
      FROM jsonb_array_elements($2::jsonb) expected
      WHERE (expected->>'asset_ref_id')::bigint = m.asset_ref_id
  )`, cveID, string(raw)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_review_suggestions s
SET status = 'superseded'
WHERE s.status = 'active'
  AND s.match_id IN (
      SELECT id FROM risk_intel_matches WHERE cve_id = $1 AND NOT active
  )`, cveID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO risk_intel_matches
  (cve_id, asset_ref_id, active, match_reasons, matcher_version,
   first_matched_at, last_matched_at, cleared_at)
SELECT $1,
       (expected->>'asset_ref_id')::bigint,
       TRUE,
       ARRAY(
           SELECT reason
           FROM jsonb_array_elements_text(expected->'match_reasons') reason
           ORDER BY reason
       ),
       $3,
       now(),
       now(),
       NULL
FROM jsonb_array_elements($2::jsonb) expected
ON CONFLICT (cve_id, asset_ref_id) DO UPDATE SET
  active = TRUE,
  cleared_at = NULL,
  last_matched_at = now(),
  revision = risk_intel_matches.revision + CASE
    WHEN NOT risk_intel_matches.active
      OR risk_intel_matches.match_reasons IS DISTINCT FROM EXCLUDED.match_reasons
      OR risk_intel_matches.matcher_version IS DISTINCT FROM EXCLUDED.matcher_version
    THEN 1 ELSE 0
  END,
  match_reasons = EXCLUDED.match_reasons,
  matcher_version = EXCLUDED.matcher_version`, cveID, string(raw), matcherVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_intel_cves
SET matched_assets = COALESCE((
      SELECT array_agg(DISTINCT (expected->>'asset_id')::bigint ORDER BY (expected->>'asset_id')::bigint)
      FROM jsonb_array_elements($2::jsonb) expected
    ), '{}'::bigint[]),
    matched_companies = COALESCE((
      SELECT array_agg(DISTINCT (expected->>'company_id')::bigint ORDER BY (expected->>'company_id')::bigint)
      FROM jsonb_array_elements($2::jsonb) expected
      WHERE (expected->>'company_id')::bigint > 0
    ), '{}'::bigint[]),
    updated_at = now()
WHERE cve_id = $1`, cveID, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

func uniqueSortedStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// RiskIntelAssets returns the fingerprint columns used for CVE matching.
func (s *RiskCalendarStore) RiskIntelAssets(ctx context.Context) ([]RiskIntelAsset, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT a.id, r.id, COALESCE(a.company_id, 0), COALESCE(a.service_product, ''), COALESCE(a.service_version, ''),
       COALESCE(array_to_json(service_cpe)::text, '[]'),
       COALESCE(array_to_json(technologies)::text, '[]'),
       COALESCE(app_name, ''), COALESCE(web_server, ''), COALESCE(service_name, '')
FROM assets a
JOIN asset_refs r
  ON r.plane = 'external'
 AND r.local_id = a.id
WHERE a.quality = 'ok'
  AND (COALESCE(array_length(a.service_cpe, 1), 0) > 0
       OR COALESCE(a.service_product, '') <> ''
       OR COALESCE(array_length(a.technologies, 1), 0) > 0)
ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RiskIntelAsset
	for rows.Next() {
		var a RiskIntelAsset
		var cpes, tech string
		if err := rows.Scan(&a.ID, &a.RefID, &a.CompanyID, &a.Product, &a.Version, &cpes, &tech,
			&a.AppName, &a.WebServer, &a.ServiceName); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(cpes), &a.CPEs)
		_ = json.Unmarshal([]byte(tech), &a.Tech)
		out = append(out, a)
	}
	return out, rows.Err()
}

// RiskIntelNeedsEPSS returns KEV or matched CVEs whose EPSS score is missing or
// stale. Unscored CVEs keep epss = 0, so a checked timestamp is what stops them
// from occupying every sync's limited batch.
func (s *RiskCalendarStore) RiskIntelNeedsEPSS(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT cve_id FROM risk_intel_cves
WHERE (kev_added_at IS NOT NULL OR COALESCE(array_length(matched_assets, 1), 0) > 0)
  AND (epss_checked_at IS NULL OR epss_checked_at < now() - interval '7 days')
ORDER BY kev_added_at DESC NULLS LAST, cvss DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RiskIntelKEVNeedsCVSS returns KEV entries that still lack a CVSS score or
// severity. The CISA KEV feed carries neither, so without an NVD lookup older
// KEV entries would stay at CVSS 0 and hide their real severity from the queue.
// CVEs with an active asset match are enriched first.
func (s *RiskCalendarStore) RiskIntelKEVNeedsCVSS(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return []string{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT c.cve_id FROM risk_intel_cves c
WHERE c.kev_added_at IS NOT NULL
  AND (c.cvss <= 0 OR COALESCE(c.severity, '') = '')
ORDER BY EXISTS (
  SELECT 1 FROM risk_intel_matches m WHERE m.cve_id = c.cve_id AND m.active
) DESC, c.kev_added_at DESC NULLS LAST, c.cve_id
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RiskIntelRecentForMatch returns recent disclosures plus every KEV entry so a
// newly ingested asset can still be matched to intelligence collected earlier.
func (s *RiskCalendarStore) RiskIntelRecentForMatch(ctx context.Context, since time.Time, limit int) ([]RiskCVEFingerprint, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT cve_id, vendor, product, COALESCE(array_to_json(cpes)::text, '[]')
FROM risk_intel_cves
WHERE (disclosed_at >= $1 OR kev_added_at IS NOT NULL)
ORDER BY disclosed_at DESC NULLS LAST, kev_added_at DESC NULLS LAST
LIMIT $2`, since.Format("2006-01-02"), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RiskCVEFingerprint
	for rows.Next() {
		var f RiskCVEFingerprint
		var cpes string
		if err := rows.Scan(&f.CVEID, &f.Vendor, &f.Product, &cpes); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(cpes), &f.CPEs)
		out = append(out, f)
	}
	return out, rows.Err()
}

// RiskIntelForMatch returns the complete fingerprint set. Daily full rematches
// use this deliberately unbounded query to repair earlier partial matcher
// output; callers page only the resulting CVE list, never this input.
func (s *RiskCalendarStore) RiskIntelForMatch(ctx context.Context) ([]RiskCVEFingerprint, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT c.cve_id, c.vendor, c.product, COALESCE(array_to_json(c.cpes)::text, '[]'),
       c.match_rules::text, c.match_rules IS NOT NULL, COALESCE(c.source, '')
FROM risk_intel_cves c
WHERE COALESCE(c.vendor, '') <> ''
   OR COALESCE(c.product, '') <> ''
   OR COALESCE(array_length(c.cpes, 1), 0) > 0
   OR EXISTS (
     SELECT 1 FROM risk_intel_matches m
     WHERE m.cve_id = c.cve_id AND m.active
   )
ORDER BY c.cve_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RiskCVEFingerprint
	for rows.Next() {
		var f RiskCVEFingerprint
		var cpes string
		var rules sql.NullString
		if err := rows.Scan(&f.CVEID, &f.Vendor, &f.Product, &cpes, &rules,
			&f.MatchRulesPresent, &f.Source); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(cpes), &f.CPEs)
		if rules.Valid && rules.String != "" {
			_ = json.Unmarshal([]byte(rules.String), &f.MatchRules)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// RiskIntelRuleStates loads the persisted NVD expression and source for a
// bounded CVE set. The matcher uses it before replacing touched matches so a
// KEV metadata merge cannot accidentally downgrade a structured NVD match.
func (s *RiskCalendarStore) RiskIntelRuleStates(ctx context.Context, cveIDs []string) (map[string]RiskCVEFingerprint, error) {
	out := map[string]RiskCVEFingerprint{}
	if len(cveIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT cve_id, match_rules::text, match_rules IS NOT NULL, COALESCE(source, '')
FROM risk_intel_cves
WHERE cve_id = ANY($1::text[])`, cveIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var state RiskCVEFingerprint
		var raw sql.NullString
		if err := rows.Scan(&state.CVEID, &raw, &state.MatchRulesPresent, &state.Source); err != nil {
			return nil, err
		}
		if raw.Valid && raw.String != "" {
			_ = json.Unmarshal([]byte(raw.String), &state.MatchRules)
		}
		out[state.CVEID] = state
	}
	return out, rows.Err()
}

// RiskIntelNeedsMatchRules identifies legacy NVD rows whose detailed
// configuration was not stored by the previous matcher. Active matches are
// backfilled first so known false positives are corrected before long-tail
// intelligence, while unresolved rows keep their previous matches.
func (s *RiskCalendarStore) RiskIntelNeedsMatchRules(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT c.cve_id
FROM risk_intel_cves c
WHERE c.match_rules IS NULL
  AND (
      c.source ~ '(^|,)nvd(,|$)'
      OR COALESCE(array_length(c.cpes, 1), 0) > 0
  )
ORDER BY EXISTS (
    SELECT 1 FROM risk_intel_matches m
    WHERE m.cve_id = c.cve_id AND m.active
) DESC, c.kev_added_at DESC NULLS LAST, c.updated_at DESC, c.cve_id
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *RiskCalendarStore) SetRiskCVEEPSS(ctx context.Context, cveID string, epss, percentile float64) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE risk_intel_cves
SET epss = $2, epss_percentile = $3, epss_checked_at = now(),
    epss_scored = TRUE, updated_at = now()
WHERE cve_id = $1`, cveID, epss, percentile)
	return err
}

// MarkRiskEPSSChecked records that the feed was asked for these CVEs even when
// it returned no row for them, so they are retried in a week rather than in the
// next six-hour pass.
func (s *RiskCalendarStore) MarkRiskEPSSChecked(ctx context.Context, cveIDs []string) error {
	if len(cveIDs) == 0 {
		return nil
	}
	raw, err := json.Marshal(cveIDs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE risk_intel_cves
SET epss_checked_at = now(), updated_at = now()
WHERE cve_id IN (SELECT jsonb_array_elements_text($1::jsonb))`, string(raw))
	return err
}

func (s *RiskCalendarStore) SyncState(ctx context.Context, source string) (time.Time, string, error) {
	var at sql.NullTime
	var msg string
	err := s.db.QueryRowContext(ctx,
		`SELECT last_sync_at, last_error FROM risk_intel_sync_state WHERE source = $1`, source).
		Scan(&at, &msg)
	if err == sql.ErrNoRows {
		return time.Time{}, "", nil
	}
	if err != nil {
		return time.Time{}, "", err
	}
	return at.Time, msg, nil
}

func (s *RiskCalendarStore) SetSyncState(ctx context.Context, source string, at time.Time, errMsg string) error {
	var atArg any
	if !at.IsZero() {
		atArg = at
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO risk_intel_sync_state (source, last_sync_at, last_error, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (source) DO UPDATE SET
  last_sync_at = COALESCE(EXCLUDED.last_sync_at, risk_intel_sync_state.last_sync_at),
  last_error = EXCLUDED.last_error,
  updated_at = now()`, source, atArg, errMsg)
	return err
}

func companyFilter(companyID int64, arg string) string {
	// Always reference the placeholder, even when no company is selected, so the
	// caller can pass a stable argument list ($3 = 0 means "all companies").
	return fmt.Sprintf(" AND (%s = 0 OR matched_companies @> ARRAY[%s::bigint])", arg, arg)
}

// Calendar returns one month of aggregates plus the events for day.
func (s *RiskCalendarStore) Calendar(ctx context.Context, companyID int64, month, day time.Time) (*RiskCalendarResponse, error) {
	start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, -1)
	if day.IsZero() {
		day = time.Now().UTC()
	}
	resp := &RiskCalendarResponse{
		Month:        start.Format("2006-01"),
		Day:          day.Format("2006-01-02"),
		Distribution: map[string]int{},
		Events:       []RiskCalendarEvent{},
		Findings:     []RiskCalendarFinding{},
		Upcoming:     []RiskCalendarUpcoming{},
	}

	byDay := make(map[string]*RiskCalendarDay)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		byDay[key] = &RiskCalendarDay{Date: key}
	}

	if err := s.fillIntelDays(ctx, companyID, start, end, byDay); err != nil {
		return nil, err
	}
	if err := s.fillFindingsDays(ctx, companyID, start, end, byDay); err != nil {
		return nil, err
	}
	if err := s.fillDistribution(ctx, companyID, start, end, resp.Distribution); err != nil {
		return nil, err
	}

	if err := s.fillDayEvents(ctx, companyID, day, resp); err != nil {
		return nil, err
	}
	if err := s.fillUpcoming(ctx, companyID, day, resp); err != nil {
		return nil, err
	}

	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		if row, ok := byDay[key]; ok {
			resp.Days = append(resp.Days, *row)
		}
	}
	if row, ok := byDay[resp.Day]; ok {
		resp.Totals = RiskCalendarTotals{Intel: row.Intel, KEV: row.KEV, Affected: row.Affected, Findings: row.Findings}
	}
	if at, msg, err := s.SyncState(ctx, "risk-intel"); err == nil {
		if !at.IsZero() {
			resp.Sync.LastSyncAt = at.UTC().Format(time.RFC3339)
		}
		resp.Sync.LastError = msg
	}
	return resp, nil
}

func (s *RiskCalendarStore) fillIntelDays(ctx context.Context, companyID int64, start, end time.Time, byDay map[string]*RiskCalendarDay) error {
	from := start.Format("2006-01-02")
	to := end.Format("2006-01-02")
	filter := companyFilter(companyID, "$3")
	rows, err := s.db.QueryContext(ctx, `
SELECT disclosed_at::text, count(*) FROM risk_intel_cves
WHERE disclosed_at BETWEEN $1 AND $2`+filter+`
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return err
		}
		if row, ok := byDay[d]; ok {
			row.Intel = n
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT kev_added_at::text, count(*) FROM risk_intel_cves
WHERE kev_added_at BETWEEN $1 AND $2`+filter+`
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return err
		}
		if row, ok := byDay[d]; ok {
			row.KEV = n
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT day::text, count(DISTINCT aid) FROM (
  SELECT disclosed_at AS day, unnest(matched_assets) AS aid FROM risk_intel_cves
  WHERE disclosed_at BETWEEN $1 AND $2
  UNION ALL
  SELECT kev_added_at AS day, unnest(matched_assets) AS aid FROM risk_intel_cves
  WHERE kev_added_at BETWEEN $1 AND $2
) t JOIN assets a ON a.id = t.aid
WHERE ($3 = 0 OR a.company_id = $3)
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return err
		}
		if row, ok := byDay[d]; ok {
			row.Affected = n
		}
	}
	return rows.Close()
}

func (s *RiskCalendarStore) fillFindingsDays(ctx context.Context, companyID int64, start, end time.Time, byDay map[string]*RiskCalendarDay) error {
	company := findingCompanyFilter(companyID, "$3")
	rows, err := s.db.QueryContext(ctx, `
SELECT created_at::date::text, count(*) FROM findings f
WHERE created_at >= $1 AND created_at < $2`+company+`
GROUP BY 1`, start, end.AddDate(0, 0, 1), companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			return err
		}
		if row, ok := byDay[d]; ok {
			row.Findings = n
		}
	}
	return rows.Err()
}

func (s *RiskCalendarStore) fillDistribution(ctx context.Context, companyID int64, start, end time.Time, out map[string]int) error {
	from := start.Format("2006-01-02")
	to := end.Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(NULLIF(severity, ''), 'unknown'), count(*) FROM risk_intel_cves
WHERE (disclosed_at BETWEEN $1 AND $2 OR kev_added_at BETWEEN $1 AND $2)`+companyFilter(companyID, "$3")+`
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sev string
		var n int
		if err := rows.Scan(&sev, &n); err != nil {
			return err
		}
		out[sev] = n
	}
	return rows.Err()
}

func (s *RiskCalendarStore) fillDayEvents(ctx context.Context, companyID int64, day time.Time, resp *RiskCalendarResponse) error {
	dayKey := day.Format("2006-01-02")
	var eventIDs [][]int64
	rows, err := s.db.QueryContext(ctx, `
SELECT cve_id, title, vendor, product, severity, cvss, epss, epss_percentile,
       COALESCE(disclosed_at::text, ''), COALESCE(kev_added_at::text, ''), COALESCE(kev_due_at::text, ''),
       COALESCE(array_to_json(matched_assets)::text, '[]')
FROM risk_intel_cves
WHERE (disclosed_at = $1 OR kev_added_at = $1)`+companyFilter(companyID, "$2")+`
ORDER BY (kev_added_at = $1) DESC, epss DESC, cvss DESC
LIMIT 40`, dayKey, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var e RiskCalendarEvent
		var assets string
		var epss, epssPercentile sql.NullFloat64
		if err := rows.Scan(&e.CVEID, &e.Title, &e.Vendor, &e.Product, &e.Severity, &e.CVSS,
			&epss, &epssPercentile, &e.DisclosedAt, &e.KEVAddedAt, &e.KEVDueAt, &assets); err != nil {
			rows.Close()
			return err
		}
		if epss.Valid {
			value := epss.Float64
			e.EPSS = &value
		}
		if epssPercentile.Valid {
			value := epssPercentile.Float64
			e.EPSSPercentile = &value
		}
		e.Kind = "intel"
		if e.KEVAddedAt == dayKey {
			e.Kind = "kev"
		}
		var ids []int64
		_ = json.Unmarshal([]byte(assets), &ids)
		e.AffectedAssets = len(ids)
		e.Assets = []RiskCalendarAsset{}
		resp.Events = append(resp.Events, e)
		eventIDs = append(eventIDs, ids)
	}
	rows.Close()

	var allIDs []int64
	for _, ids := range eventIDs {
		allIDs = append(allIDs, ids...)
	}

	var findingIDs [][]int64
	var findingRowIDs []int64
	rows, err = s.db.QueryContext(ctx, `
SELECT f.id, f.name, f.vulnclass, f.severity, f.status, COALESCE(f.task_id, 0),
       f.created_at::text, COALESCE(f.asset_ids::text, '[]')
FROM findings f
WHERE f.created_at >= $1 AND f.created_at < $2`+findingCompanyFilter(companyID, "$3")+`
ORDER BY f.created_at DESC LIMIT 20`, day, day.AddDate(0, 0, 1), companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f RiskCalendarFinding
		var assets string
		if err := rows.Scan(&f.ID, &f.Name, &f.VulnClass, &f.Severity, &f.Status, &f.TaskID, &f.CreatedAt, &assets); err != nil {
			rows.Close()
			return err
		}
		var ids []int64
		_ = json.Unmarshal([]byte(assets), &ids)
		allIDs = append(allIDs, ids...)
		f.Assets = []RiskCalendarAsset{}
		resp.Findings = append(resp.Findings, f)
		findingIDs = append(findingIDs, ids)
		findingRowIDs = append(findingRowIDs, f.ID)
	}
	rows.Close()

	findingRefs := map[int64][]RiskCalendarAssetRef{}
	if len(findingRowIDs) > 0 {
		raw, _ := json.Marshal(findingRowIDs)
		refRows, refErr := s.db.QueryContext(ctx, `
SELECT far.finding_id, r.id, r.plane, r.kind,
       COALESCE(NULLIF(r.display_name, ''), r.ref_key),
       CASE WHEN s.kind='company' THEN 'company:' || s.company_id::text ELSE 'unassigned' END
FROM finding_asset_refs far
JOIN asset_refs r ON r.id = far.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
WHERE far.finding_id IN (SELECT jsonb_array_elements_text($1::jsonb)::bigint)
ORDER BY far.finding_id, CASE WHEN r.plane='external' THEN 0 ELSE 1 END, r.id`, string(raw))
		if refErr != nil {
			return refErr
		}
		for refRows.Next() {
			var findingID int64
			var ref RiskCalendarAssetRef
			if err := refRows.Scan(&findingID, &ref.RefID, &ref.Plane, &ref.Kind, &ref.Name, &ref.OwnerScope); err != nil {
				refRows.Close()
				return err
			}
			findingRefs[findingID] = append(findingRefs[findingID], ref)
		}
		if err := refRows.Err(); err != nil {
			refRows.Close()
			return err
		}
		refRows.Close()
	}

	names, err := s.assetNames(ctx, allIDs)
	if err != nil {
		return err
	}
	for i := range resp.Events {
		resp.Events[i].Assets = namesFor(eventIDs[i], names, companyID)
		resp.Events[i].AffectedAssets = len(resp.Events[i].Assets)
	}
	for i := range resp.Findings {
		resp.Findings[i].Assets = namesFor(findingIDs[i], names, companyID)
		resp.Findings[i].AssetRefs = findingRefs[findingRowIDs[i]]
	}
	return nil
}

func findingCompanyFilter(companyID int64, arg string) string {
	return fmt.Sprintf(` AND (%s = 0
		OR EXISTS (
			SELECT 1 FROM finding_asset_refs far
			JOIN asset_refs r ON r.id = far.asset_ref_id
			JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
			WHERE far.finding_id = f.id AND s.kind = 'company' AND s.company_id = %s))`,
		arg, arg)
}

func (s *RiskCalendarStore) assetNames(ctx context.Context, ids []int64) (map[int64]RiskCalendarAsset, error) {
	out := map[int64]RiskCalendarAsset{}
	if len(ids) == 0 {
		return out, nil
	}
	raw, _ := json.Marshal(ids)
	rows, err := s.db.QueryContext(ctx, `
SELECT a.id, COALESCE(a.company_id, 0),
       COALESCE(NULLIF(a.domain, ''), NULLIF(a.ip, ''), NULLIF(a.app_name, ''),
                NULLIF(a.service_name, ''), 'asset #' || a.id),
       COALESCE(c.name, '')
FROM assets a LEFT JOIN companies c ON c.id = a.company_id
WHERE a.id IN (SELECT jsonb_array_elements_text($1::jsonb)::bigint)`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a RiskCalendarAsset
		if err := rows.Scan(&a.ID, &a.CompanyID, &a.Name, &a.CompanyName); err != nil {
			return nil, err
		}
		out[a.ID] = a
	}
	return out, rows.Err()
}

func namesFor(ids []int64, names map[int64]RiskCalendarAsset, companyID int64) []RiskCalendarAsset {
	out := make([]RiskCalendarAsset, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		if a, ok := names[id]; ok {
			if companyID > 0 && a.CompanyID != companyID {
				continue
			}
			out = append(out, a)
			seen[id] = true
		}
	}
	return out
}

func (s *RiskCalendarStore) fillUpcoming(ctx context.Context, companyID int64, day time.Time, resp *RiskCalendarResponse) error {
	if day.IsZero() {
		day = time.Now()
	}
	from := day.Format("2006-01-02")
	to := day.AddDate(0, 0, 14).Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
SELECT kev_due_at::text, count(DISTINCT c.cve_id), count(DISTINCT aid)
FROM risk_intel_cves c CROSS JOIN LATERAL unnest(c.matched_assets) AS aid
JOIN assets a ON a.id = aid
WHERE c.kev_due_at BETWEEN $1 AND $2
  AND ($3 = 0 OR a.company_id = $3)
GROUP BY 1 ORDER BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u RiskCalendarUpcoming
		if err := rows.Scan(&u.Date, &u.KEV, &u.Affected); err != nil {
			return err
		}
		resp.Upcoming = append(resp.Upcoming, u)
	}
	return rows.Err()
}
