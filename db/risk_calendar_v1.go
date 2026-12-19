package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// RiskCalendarOptions carries request-scoped paging and the server-authoritative
// clock. Loc is used for finding timestamps; external intelligence dates are
// calendar dates and do not shift with a timezone.
type RiskCalendarOptions struct {
	Today         time.Time
	Loc           *time.Location
	Timezone      string
	AsOf          string
	DueSoonDays   int
	EventLimit    int
	EventOffset   int
	FindingLimit  int
	FindingOffset int
}

func riskMatchedExists(alias, arg string) string {
	return fmt.Sprintf(`EXISTS (
		SELECT 1
		FROM risk_intel_matches m
		JOIN asset_refs r ON r.id = m.asset_ref_id
		JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
		WHERE m.cve_id = %[1]s.cve_id
		  AND m.active
		  AND (%[2]s = 0 OR (s.kind = 'company' AND s.company_id = %[2]s))
	)`, alias, arg)
}

func riskCompanyFilter(alias, arg string) string {
	return fmt.Sprintf(" AND (%s = 0 OR %s)", arg, riskMatchedExists(alias, arg))
}

// CalendarV1 is the additive V1 response. It reads active stable matches rather
// than the legacy arrays and makes every list boundary explicit.
func (s *RiskCalendarStore) CalendarV1(
	ctx context.Context,
	companyID int64,
	month, day time.Time,
	opts RiskCalendarOptions,
) (*RiskCalendarResponse, error) {
	if opts.Loc == nil {
		opts.Loc = time.UTC
	}
	if opts.Timezone == "" {
		opts.Timezone = "UTC"
	}
	if opts.Today.IsZero() {
		opts.Today = time.Now().In(opts.Loc)
	}
	opts.Today = time.Date(opts.Today.Year(), opts.Today.Month(), opts.Today.Day(), 0, 0, 0, 0, opts.Loc)
	if opts.DueSoonDays <= 0 {
		opts.DueSoonDays = 7
	}
	if opts.EventLimit <= 0 {
		opts.EventLimit = 40
	}
	if opts.FindingLimit <= 0 {
		opts.FindingLimit = 20
	}
	if opts.EventOffset < 0 {
		opts.EventOffset = 0
	}
	if opts.FindingOffset < 0 {
		opts.FindingOffset = 0
	}
	start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, -1)
	if day.IsZero() {
		day = opts.Today
	}
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	todayDate := opts.Today.Format("2006-01-02")
	resp := &RiskCalendarResponse{
		Month:         start.Format("2006-01"),
		Day:           day.Format("2006-01-02"),
		Today:         todayDate,
		AsOf:          opts.AsOf,
		Timezone:      opts.Timezone,
		DueSoonDays:   opts.DueSoonDays,
		Distribution:  map[string]int{},
		Events:        []RiskCalendarEvent{},
		Findings:      []RiskCalendarFinding{},
		Upcoming:      []RiskCalendarUpcoming{},
		EventOffset:   opts.EventOffset,
		EventLimit:    opts.EventLimit,
		FindingOffset: opts.FindingOffset,
		FindingLimit:  opts.FindingLimit,
	}

	byDay := make(map[string]*RiskCalendarDay)
	for current := start; !current.After(end); current = current.AddDate(0, 0, 1) {
		key := current.Format("2006-01-02")
		byDay[key] = &RiskCalendarDay{Date: key}
	}
	if err := s.fillIntelDaysV1(ctx, companyID, start, end, byDay); err != nil {
		return nil, err
	}
	if err := s.fillFindingsDaysV1(ctx, companyID, start, end, opts.Timezone, byDay); err != nil {
		return nil, err
	}
	if err := s.fillDistributionV1(ctx, companyID, start, end, resp.Distribution); err != nil {
		return nil, err
	}
	if err := s.fillDayEventsV1(ctx, companyID, day, todayDate, opts.DueSoonDays, opts, resp); err != nil {
		return nil, err
	}
	if err := s.fillDueSummariesV1(ctx, companyID, todayDate, opts.DueSoonDays, resp); err != nil {
		return nil, err
	}
	if err := s.fillUpcomingV1(ctx, companyID, todayDate, resp); err != nil {
		return nil, err
	}
	for current := start; !current.After(end); current = current.AddDate(0, 0, 1) {
		key := current.Format("2006-01-02")
		resp.Days = append(resp.Days, *byDay[key])
	}
	if row, ok := byDay[resp.Day]; ok {
		resp.Totals = RiskCalendarTotals{
			Intel: row.Intel, KEV: row.KEV, Affected: row.Affected, Findings: row.Findings,
		}
	}
	sources, err := s.riskCalendarSyncSources(ctx)
	if err != nil {
		return nil, err
	}
	resp.Sync.Sources = sources
	if row, ok := sources["risk-intel"]; ok {
		resp.Sync.LastSyncAt = row.LastSyncAt
		resp.Sync.LastError = row.LastError
	}
	return resp, nil
}

func (s *RiskCalendarStore) fillIntelDaysV1(
	ctx context.Context,
	companyID int64,
	start, end time.Time,
	byDay map[string]*RiskCalendarDay,
) error {
	from, to := start.Format("2006-01-02"), end.Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
SELECT disclosed_at::text, count(*) FROM risk_intel_cves c
WHERE disclosed_at BETWEEN $1 AND $2`+riskCompanyFilter("c", "$3")+`
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var date string
		var count int
		if err := rows.Scan(&date, &count); err != nil {
			rows.Close()
			return err
		}
		if row := byDay[date]; row != nil {
			row.Intel = count
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT kev_added_at::text, count(*) FROM risk_intel_cves c
WHERE kev_added_at BETWEEN $1 AND $2`+riskCompanyFilter("c", "$3")+`
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var date string
		var count int
		if err := rows.Scan(&date, &count); err != nil {
			rows.Close()
			return err
		}
		if row := byDay[date]; row != nil {
			row.KEV = count
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT activity.day::text, count(DISTINCT m.asset_ref_id)
FROM (
    SELECT c.cve_id, c.disclosed_at AS day FROM risk_intel_cves c
    WHERE c.disclosed_at BETWEEN $1 AND $2
    UNION
    SELECT c.cve_id, c.kev_added_at AS day FROM risk_intel_cves c
    WHERE c.kev_added_at BETWEEN $1 AND $2
) activity
JOIN risk_intel_matches m ON m.cve_id = activity.cve_id AND m.active
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
WHERE ($3 = 0 OR (s.kind = 'company' AND s.company_id = $3))
GROUP BY 1`, from, to, companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var count int
		if err := rows.Scan(&date, &count); err != nil {
			return err
		}
		if row := byDay[date]; row != nil {
			row.Affected = count
		}
	}
	return rows.Err()
}

func (s *RiskCalendarStore) fillFindingsDaysV1(
	ctx context.Context,
	companyID int64,
	start, end time.Time,
	timezone string,
	byDay map[string]*RiskCalendarDay,
) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT ((f.created_at AT TIME ZONE $4)::date)::text, count(*)
FROM findings f
WHERE ((f.created_at AT TIME ZONE $4)::date) BETWEEN $1::date AND $2::date`+
		findingCompanyFilter(companyID, "$3")+`
GROUP BY 1`,
		start.Format("2006-01-02"), end.Format("2006-01-02"), companyID, timezone)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var count int
		if err := rows.Scan(&date, &count); err != nil {
			return err
		}
		if row := byDay[date]; row != nil {
			row.Findings = count
		}
	}
	return rows.Err()
}

func (s *RiskCalendarStore) fillDistributionV1(
	ctx context.Context,
	companyID int64,
	start, end time.Time,
	out map[string]int,
) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(NULLIF(c.severity, ''), 'unknown'), count(*)
FROM risk_intel_cves c
WHERE (c.disclosed_at BETWEEN $1 AND $2 OR c.kev_added_at BETWEEN $1 AND $2)`+
		riskCompanyFilter("c", "$3")+`
GROUP BY 1`,
		start.Format("2006-01-02"), end.Format("2006-01-02"), companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var severity string
		var count int
		if err := rows.Scan(&severity, &count); err != nil {
			return err
		}
		out[severity] = count
	}
	return rows.Err()
}

func (s *RiskCalendarStore) fillDayEventsV1(
	ctx context.Context,
	companyID int64,
	day time.Time,
	today string,
	dueSoonDays int,
	opts RiskCalendarOptions,
	resp *RiskCalendarResponse,
) error {
	dayKey := day.Format("2006-01-02")
	dueSoon := opts.Today.AddDate(0, 0, dueSoonDays).Format("2006-01-02")
	where := `WHERE (c.disclosed_at = $1 OR c.kev_added_at = $1 OR c.kev_due_at = $1)` +
		riskCompanyFilter("c", "$2")
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM risk_intel_cves c `+where, dayKey, companyID).
		Scan(&resp.EventTotal); err != nil {
		return err
	}

	rows, err := s.db.QueryContext(ctx, `
WITH scoped AS (
    SELECT c.*, `+riskMatchedExists("c", "$2")+` AS matched
    FROM risk_intel_cves c
    `+where+`
)
SELECT cve_id, title, vendor, product, severity, cvss, epss, epss_percentile, epss_scored,
       COALESCE(epss_checked_at::text, ''),
       COALESCE(disclosed_at::text, ''), COALESCE(kev_added_at::text, ''),
       COALESCE(kev_due_at::text, ''), matched
FROM scoped c
ORDER BY CASE
    WHEN matched AND c.kev_due_at < $3::date THEN 0
    WHEN matched AND c.kev_due_at BETWEEN $3::date AND $4::date THEN 1
    WHEN matched AND c.kev_added_at IS NOT NULL THEN 2
    WHEN matched THEN 3
    ELSE 4
END, c.kev_due_at ASC NULLS LAST, c.cve_id ASC
LIMIT $5 OFFSET $6`, dayKey, companyID, today, dueSoon, opts.EventLimit, opts.EventOffset)
	if err != nil {
		return err
	}
	for rows.Next() {
		var event RiskCalendarEvent
		var epss, percentile float64
		var checkedAt string
		var epssScored bool
		if err := rows.Scan(
			&event.CVEID, &event.Title, &event.Vendor, &event.Product,
			&event.Severity, &event.CVSS, &epss, &percentile, &epssScored, &checkedAt,
			&event.DisclosedAt, &event.KEVAddedAt, &event.KEVDueAt, &event.Matched,
		); err != nil {
			rows.Close()
			return err
		}
		if epssScored {
			event.EPSS = &epss
			event.EPSSPercentile = &percentile
		}
		event.EPSCheckedAt = checkedAt
		event.Kind = "intel"
		if event.KEVAddedAt == dayKey || event.KEVDueAt == dayKey {
			event.Kind = "kev"
		}
		if event.DisclosedAt == dayKey {
			event.DateRoles = append(event.DateRoles, "disclosed")
		}
		if event.KEVAddedAt == dayKey {
			event.DateRoles = append(event.DateRoles, "kev_added")
		}
		if event.KEVDueAt == dayKey {
			event.DateRoles = append(event.DateRoles, "cisa_due")
		}
		event.Priority = riskEventPriority(event.Matched, event.KEVDueAt, event.KEVAddedAt, today, dueSoon)
		event.Assets = []RiskCalendarAsset{}
		event.MatchReasons = []string{}
		resp.Events = append(resp.Events, event)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	resp.EventHasMore = opts.EventOffset+len(resp.Events) < resp.EventTotal
	if err := s.fillEventAssetsV1(ctx, companyID, resp); err != nil {
		return err
	}
	return s.fillDayFindingsV1(ctx, companyID, day, opts, resp)
}

func riskEventPriority(matched bool, dueAt, kevAddedAt, today, dueSoon string) string {
	switch {
	case matched && dueAt != "" && dueAt < today:
		return "cisa_due_passed"
	case matched && dueAt != "" && dueAt >= today && dueAt <= dueSoon:
		return "cisa_due_within_7d"
	case matched && kevAddedAt != "":
		return "matched_kev"
	case matched:
		return "matched_intel"
	default:
		return "unmatched_activity"
	}
}

func (s *RiskCalendarStore) fillEventAssetsV1(
	ctx context.Context,
	companyID int64,
	resp *RiskCalendarResponse,
) error {
	if len(resp.Events) == 0 {
		return nil
	}
	ids := make([]string, 0, len(resp.Events))
	for _, event := range resp.Events {
		ids = append(ids, event.CVEID)
	}
	raw, _ := json.Marshal(ids)
	rows, err := s.db.QueryContext(ctx, `
SELECT m.cve_id, r.id, COALESCE(r.local_id, 0), r.kind,
       COALESCE(NULLIF(r.display_name, ''), NULLIF(a.domain, ''), NULLIF(a.ip, ''),
                NULLIF(a.app_name, ''), NULLIF(a.service_name, ''), r.ref_key),
       COALESCE(a.url, ''), COALESCE(a.ip, ''), a.port, COALESCE(a.service_name, ''),
       a.status_code, COALESCE(a.page_title, ''),
       CASE WHEN s.kind = 'company' THEN s.company_id ELSE 0 END,
       COALESCE(company.name, ''),
       array_to_json(m.match_reasons)::text
FROM risk_intel_matches m
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
LEFT JOIN assets a ON a.id = r.local_id
LEFT JOIN companies company
  ON s.kind = 'company' AND company.id = s.company_id
WHERE m.active
  AND m.cve_id IN (SELECT jsonb_array_elements_text($1::jsonb))
  AND ($2 = 0 OR (s.kind = 'company' AND s.company_id = $2))
ORDER BY m.cve_id, r.id`, string(raw), companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	byCVE := make(map[string][]RiskCalendarAsset)
	reasonsByCVE := make(map[string]map[string]bool)
	for rows.Next() {
		var cveID, reasonsJSON string
		var asset RiskCalendarAsset
		if err := rows.Scan(
			&cveID, &asset.RefID, &asset.ID, &asset.Kind, &asset.Name,
			&asset.URL, &asset.IP, &asset.Port, &asset.ServiceName,
			&asset.StatusCode, &asset.PageTitle,
			&asset.CompanyID, &asset.CompanyName, &reasonsJSON,
		); err != nil {
			return err
		}
		asset.URL = riskCalendarDisplayURL(asset.URL)
		_ = json.Unmarshal([]byte(reasonsJSON), &asset.MatchReasons)
		sort.Strings(asset.MatchReasons)
		byCVE[cveID] = append(byCVE[cveID], asset)
		if reasonsByCVE[cveID] == nil {
			reasonsByCVE[cveID] = make(map[string]bool)
		}
		for _, reason := range asset.MatchReasons {
			reasonsByCVE[cveID][reason] = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for index := range resp.Events {
		event := &resp.Events[index]
		event.Assets = byCVE[event.CVEID]
		if event.Assets == nil {
			event.Assets = []RiskCalendarAsset{}
		}
		event.AffectedAssets = len(event.Assets)
		for reason := range reasonsByCVE[event.CVEID] {
			event.MatchReasons = append(event.MatchReasons, reason)
		}
		sort.Strings(event.MatchReasons)
	}
	return nil
}

func riskCalendarDisplayURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}

func (s *RiskCalendarStore) fillDayFindingsV1(
	ctx context.Context,
	companyID int64,
	day time.Time,
	opts RiskCalendarOptions,
	resp *RiskCalendarResponse,
) error {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, opts.Loc).UTC()
	end := start.AddDate(0, 0, 1)
	where := ` WHERE f.created_at >= $1 AND f.created_at < $2` + findingCompanyFilter(companyID, "$3")
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM findings f`+where, start, end, companyID).
		Scan(&resp.FindingTotal); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT f.id, f.name, f.vulnclass, f.severity, f.status, COALESCE(f.task_id, 0),
       f.created_at::text, COALESCE(f.asset_ids::text, '[]')
FROM findings f`+where+`
ORDER BY f.created_at DESC, f.id DESC
LIMIT $4 OFFSET $5`, start, end, companyID, opts.FindingLimit, opts.FindingOffset)
	if err != nil {
		return err
	}
	var allAssetIDs []int64
	var findingAssetIDs [][]int64
	var findingIDs []int64
	for rows.Next() {
		var finding RiskCalendarFinding
		var assetIDsJSON string
		if err := rows.Scan(
			&finding.ID, &finding.Name, &finding.VulnClass, &finding.Severity,
			&finding.Status, &finding.TaskID, &finding.CreatedAt, &assetIDsJSON,
		); err != nil {
			rows.Close()
			return err
		}
		var assetIDs []int64
		_ = json.Unmarshal([]byte(assetIDsJSON), &assetIDs)
		allAssetIDs = append(allAssetIDs, assetIDs...)
		findingAssetIDs = append(findingAssetIDs, assetIDs)
		findingIDs = append(findingIDs, finding.ID)
		finding.Assets = []RiskCalendarAsset{}
		resp.Findings = append(resp.Findings, finding)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	resp.FindingHasMore = opts.FindingOffset+len(resp.Findings) < resp.FindingTotal

	refsByFinding := map[int64][]RiskCalendarAssetRef{}
	if len(findingIDs) > 0 {
		raw, _ := json.Marshal(findingIDs)
		refRows, err := s.db.QueryContext(ctx, `
SELECT far.finding_id, r.id, r.plane, r.kind,
       COALESCE(NULLIF(r.display_name, ''), r.ref_key),
       CASE WHEN s.kind = 'company' THEN 'company:' || s.company_id::text ELSE 'unassigned' END
FROM finding_asset_refs far
JOIN asset_refs r ON r.id = far.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
WHERE far.finding_id IN (SELECT jsonb_array_elements_text($1::jsonb)::bigint)
ORDER BY far.finding_id, CASE WHEN r.plane = 'external' THEN 0 ELSE 1 END, r.id`, string(raw))
		if err != nil {
			return err
		}
		for refRows.Next() {
			var findingID int64
			var ref RiskCalendarAssetRef
			if err := refRows.Scan(&findingID, &ref.RefID, &ref.Plane, &ref.Kind, &ref.Name, &ref.OwnerScope); err != nil {
				refRows.Close()
				return err
			}
			refsByFinding[findingID] = append(refsByFinding[findingID], ref)
		}
		if err := refRows.Err(); err != nil {
			refRows.Close()
			return err
		}
		refRows.Close()
	}
	names, err := s.assetNames(ctx, allAssetIDs)
	if err != nil {
		return err
	}
	for index := range resp.Findings {
		finding := &resp.Findings[index]
		finding.Assets = namesFor(findingAssetIDs[index], names, companyID)
		finding.AssetRefs = refsByFinding[finding.ID]
	}
	return nil
}

func (s *RiskCalendarStore) fillDueSummariesV1(
	ctx context.Context,
	companyID int64,
	today string,
	dueSoonDays int,
	resp *RiskCalendarResponse,
) error {
	dueSoon, err := time.Parse("2006-01-02", today)
	if err != nil {
		return err
	}
	until := dueSoon.AddDate(0, 0, dueSoonDays).Format("2006-01-02")
	query := `
SELECT count(DISTINCT c.cve_id), count(DISTINCT m.asset_ref_id)
FROM risk_intel_cves c
JOIN risk_intel_matches m ON m.cve_id = c.cve_id AND m.active
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
WHERE %s
  AND ($2 = 0 OR (s.kind = 'company' AND s.company_id = $2))`
	if err := s.db.QueryRowContext(ctx, fmt.Sprintf(query, `c.kev_due_at < $1::date`), today, companyID).
		Scan(&resp.CISADuePassed.Count, &resp.CISADuePassed.AffectedAssets); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx,
		fmt.Sprintf(query, `c.kev_due_at BETWEEN $1::date AND $3::date`),
		today, companyID, until,
	).Scan(&resp.CISADueSoon.Count, &resp.CISADueSoon.AffectedAssets); err != nil {
		return err
	}
	return nil
}

func (s *RiskCalendarStore) fillUpcomingV1(
	ctx context.Context,
	companyID int64,
	today string,
	resp *RiskCalendarResponse,
) error {
	end, err := time.Parse("2006-01-02", today)
	if err != nil {
		return err
	}
	until := end.AddDate(0, 0, 14).Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
SELECT c.kev_due_at::text, count(DISTINCT c.cve_id), count(DISTINCT m.asset_ref_id)
FROM risk_intel_cves c
JOIN risk_intel_matches m ON m.cve_id = c.cve_id AND m.active
JOIN asset_refs r ON r.id = m.asset_ref_id
JOIN asset_owner_scopes s ON s.id = r.owner_scope_id
WHERE c.kev_due_at BETWEEN $1::date AND $2::date
  AND ($3 = 0 OR (s.kind = 'company' AND s.company_id = $3))
GROUP BY 1
ORDER BY 1`, today, until, companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var upcoming RiskCalendarUpcoming
		if err := rows.Scan(&upcoming.Date, &upcoming.KEV, &upcoming.Affected); err != nil {
			return err
		}
		resp.Upcoming = append(resp.Upcoming, upcoming)
	}
	return rows.Err()
}

func (s *RiskCalendarStore) riskCalendarSyncSources(ctx context.Context) (map[string]RiskCalendarSyncSource, error) {
	out := make(map[string]RiskCalendarSyncSource)
	for _, source := range []string{
		"risk-intel", "risk-intel-kev", "risk-intel-nvd", "risk-intel-epss", "risk-match",
	} {
		out[source] = RiskCalendarSyncSource{Status: "never"}
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT source, last_sync_at, last_error
FROM risk_intel_sync_state
WHERE source IN ('risk-intel', 'risk-intel-kev', 'risk-intel-nvd', 'risk-intel-epss', 'risk-match')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var source, message string
		var at sql.NullTime
		if err := rows.Scan(&source, &at, &message); err != nil {
			return nil, err
		}
		state := RiskCalendarSyncSource{LastError: message, Status: "never"}
		if at.Valid {
			state.LastSyncAt = at.Time.UTC().Format(time.RFC3339)
			state.Status = "success"
		}
		if strings.TrimSpace(message) != "" {
			state.Status = "error"
		}
		out[source] = state
	}
	return out, rows.Err()
}
