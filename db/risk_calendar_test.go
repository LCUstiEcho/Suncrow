package db

import (
	"context"
	"fmt"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCleanRiskTextKeepsValidUTF8(t *testing.T) {
	got := cleanRiskText("CVE\xc5\xe2文本")
	if !utf8.ValidString(got) {
		t.Fatalf("cleanRiskText returned invalid UTF-8: %q", got)
	}
}

func TestRiskCalendarDisplayURLRemovesSensitiveURLParts(t *testing.T) {
	tests := map[string]string{
		"https://user:pass@Portal.Example.com:443/a/b?token=secret&utm_source=x#frag": "https://Portal.Example.com:443/a/b",
		"https://example.com/?session=secret":                                         "https://example.com/",
		"javascript:alert(1)":                                                         "",
		"/relative/path":                                                              "",
	}
	for raw, want := range tests {
		if got := riskCalendarDisplayURL(raw); got != want {
			t.Errorf("riskCalendarDisplayURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestRiskCalendarAggregatesMonthAndFiltersCompany(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_calendar"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	ctx := context.Background()
	store := d.RiskCalendar()
	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("risk-cal-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Companies().DeleteCompany(companyID) //nolint:errcheck

	otherID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("risk-cal-other-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Companies().DeleteCompany(otherID) //nolint:errcheck

	assetID := seedTreeAsset(t, d, "service", map[string]any{
		"company_id":   companyID,
		"domain":       "risk-calendar.example",
		"root_domain":  "risk-calendar.example",
		"url":          "https://risk-calendar.example",
		"port":         443,
		"service_type": "http",
	})
	defer d.Exec(`DELETE FROM assets WHERE id = $1`, assetID) //nolint:errcheck

	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	due := day.AddDate(0, 0, 9)
	cveID := fmt.Sprintf("CVE-TEST-%d", suffix)
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID:       cveID,
		Title:       "Risk calendar test",
		Vendor:      "Suncrow",
		Product:     "Calendar",
		Severity:    "high",
		CVSS:        8.1,
		DisclosedAt: day.Format("2006-01-02"),
		KEVAddedAt:  day.Format("2006-01-02"),
		KEVDueAt:    due.Format("2006-01-02"),
		CPEs:        []string{"cpe:2.3:a:suncrow:calendar:*:*:*:*:*:*:*:*"},
		Source:      "test",
	}); err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id = $1`, cveID) //nolint:errcheck
	if err := store.SetRiskCVEAssets(ctx, cveID, []int64{assetID}, []int64{companyID}); err != nil {
		t.Fatal(err)
	}
	fingerprints, err := store.RiskIntelRecentForMatch(ctx, day.AddDate(0, 0, -30), 100)
	if err != nil {
		t.Fatal(err)
	}
	foundFingerprint := false
	for _, f := range fingerprints {
		if f.CVEID == cveID {
			foundFingerprint = f.Vendor == "Suncrow" && f.Product == "Calendar" && len(f.CPEs) == 1
		}
	}
	if !foundFingerprint {
		t.Fatalf("recent match fingerprints did not include %s: %+v", cveID, fingerprints)
	}

	task, err := d.CreateTask("risk calendar findings", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID) //nolint:errcheck
	if _, err := d.AddFinding(task.ID, 0, "sqli", "Risk calendar finding", "high", "", "", "test", []int64{assetID}); err != nil {
		t.Fatal(err)
	}
	defer d.DeleteFindingsByTask(task.ID) //nolint:errcheck

	resp, err := store.Calendar(ctx, companyID, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Totals.Intel != 1 || resp.Totals.KEV != 1 || resp.Totals.Affected != 1 || resp.Totals.Findings != 1 {
		t.Fatalf("totals = %+v, want one intel/KEV/affected/finding", resp.Totals)
	}
	if resp.Distribution["high"] != 1 {
		t.Fatalf("distribution = %v, want one high", resp.Distribution)
	}
	if len(resp.Events) != 1 || resp.Events[0].AffectedAssets != 1 || len(resp.Events[0].Assets) != 1 {
		t.Fatalf("events = %+v", resp.Events)
	}
	if len(resp.Findings) != 1 || len(resp.Findings[0].Assets) != 1 {
		t.Fatalf("findings = %+v", resp.Findings)
	}
	if len(resp.Upcoming) != 1 || resp.Upcoming[0].Date != due.Format("2006-01-02") || resp.Upcoming[0].KEV != 1 {
		t.Fatalf("upcoming = %+v", resp.Upcoming)
	}

	// All-companies mode must keep a stable argument list (company_id = 0).
	all, err := store.Calendar(ctx, 0, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if all.Totals.Intel != 1 || all.Totals.Findings != 1 {
		t.Fatalf("all-company totals = %+v", all.Totals)
	}

	// Unmatched company sees the finding? It must not: both the intel match and
	// the finding's asset are attributed to the first company.
	other, err := store.Calendar(ctx, otherID, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if other.Totals.Intel != 0 || other.Totals.Findings != 0 {
		t.Fatalf("other-company totals = %+v, want zero", other.Totals)
	}
}

func TestReplaceRiskCVEMatchesIsCompleteIdempotentAndClearsToEmpty(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_matches"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	ctx := context.Background()
	store := d.RiskCalendar()
	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("risk-match-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Companies().DeleteCompany(companyID) //nolint:errcheck

	assetID := seedTreeAsset(t, d, "service", map[string]any{
		"company_id": companyID, "domain": "risk-match.example",
		"root_domain": "risk-match.example", "service_type": "http",
		"url":          "https://risk-match.example/portal?token=secret&utm_source=test#frag",
		"ip":           "203.0.113.10",
		"port":         443,
		"service_name": "HTTPS",
		"status_code":  200,
		"page_title":   "Risk match portal",
	})
	defer d.Exec(`DELETE FROM assets WHERE id = $1`, assetID) //nolint:errcheck
	var refID int64
	if err := d.QueryRowContext(ctx, `
SELECT id FROM asset_refs WHERE plane = 'external' AND local_id = $1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	cveID := fmt.Sprintf("CVE-MATCH-%d", suffix)
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: cveID, Title: "Stable match test", Severity: "high", CVSS: 8.0,
		DisclosedAt: day.Format("2006-01-02"), KEVAddedAt: day.Format("2006-01-02"),
		KEVDueAt: day.AddDate(0, 0, 2).Format("2006-01-02"), Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id = $1`, cveID) //nolint:errcheck

	match := RiskIntelMatch{
		AssetRefID: refID, AssetID: assetID, CompanyID: companyID,
		Reasons: []string{"cpe_exact_version"},
	}
	if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", []RiskIntelMatch{match}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", []RiskIntelMatch{match}); err != nil {
		t.Fatal(err)
	}
	var active, total int
	var revision int64
	if err := d.QueryRowContext(ctx, `
SELECT count(*) FILTER (WHERE active), count(*), max(revision)
FROM risk_intel_matches WHERE cve_id = $1`, cveID).Scan(&active, &total, &revision); err != nil {
		t.Fatal(err)
	}
	if active != 1 || total != 1 || revision != 1 {
		t.Fatalf("idempotent replace active/total/revision = %d/%d/%d, want 1/1/1", active, total, revision)
	}
	var assetCount, companyCount int
	var firstAsset, firstCompany int64
	if err := d.QueryRowContext(ctx, `
SELECT cardinality(matched_assets), cardinality(matched_companies),
       COALESCE(matched_assets[1], 0), COALESCE(matched_companies[1], 0)
FROM risk_intel_cves WHERE cve_id = $1`, cveID).
		Scan(&assetCount, &companyCount, &firstAsset, &firstCompany); err != nil {
		t.Fatal(err)
	}
	if assetCount != 1 || firstAsset != assetID || companyCount != 1 || firstCompany != companyID {
		t.Fatalf("compatibility arrays = %d/%d (%d/%d)", assetCount, companyCount, firstAsset, firstCompany)
	}
	if err := store.SetRiskCVEEPSS(ctx, cveID, 0, 0); err != nil {
		t.Fatal(err)
	}

	resp, err := store.CalendarV1(ctx, companyID, day, day, RiskCalendarOptions{
		Today: day, Loc: time.UTC, Timezone: "UTC", AsOf: now.Format(time.RFC3339),
		DueSoonDays: 7, EventLimit: 40, FindingLimit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Totals.Intel != 1 || resp.Totals.Affected != 1 || len(resp.Events) != 1 {
		t.Fatalf("CalendarV1 totals/events = %+v / %+v", resp.Totals, resp.Events)
	}
	if resp.Events[0].AffectedAssets != 1 || len(resp.Events[0].Assets) != 1 || !resp.Events[0].Matched {
		t.Fatalf("CalendarV1 event did not read stable matches: %+v", resp.Events[0])
	}
	if resp.Events[0].EPSS == nil || *resp.Events[0].EPSS != 0 {
		t.Fatalf("a returned 0.0 EPSS must remain scored: %+v", resp.Events[0].EPSS)
	}
	asset := resp.Events[0].Assets[0]
	if asset.Kind != "service" ||
		asset.URL != "https://risk-match.example/portal" ||
		asset.IP != "203.0.113.10" ||
		asset.Port == nil || *asset.Port != 443 ||
		asset.ServiceName != "HTTPS" ||
		asset.StatusCode == nil || *asset.StatusCode != 200 ||
		asset.PageTitle != "Risk match portal" {
		t.Fatalf("CalendarV1 asset metadata = %+v", asset)
	}
	if resp.CISADueSoon.Count != 1 || resp.CISADueSoon.AffectedAssets != 1 {
		t.Fatalf("due summary = %+v", resp.CISADueSoon)
	}

	if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", []RiskIntelMatch{}); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRowContext(ctx, `
SELECT count(*) FILTER (WHERE active), count(*), max(revision)
FROM risk_intel_matches WHERE cve_id = $1`, cveID).Scan(&active, &total, &revision); err != nil {
		t.Fatal(err)
	}
	if active != 0 || total != 1 || revision != 2 {
		t.Fatalf("empty replace active/total/revision = %d/%d/%d, want 0/1/2", active, total, revision)
	}
	if err := d.QueryRowContext(ctx, `
SELECT cardinality(matched_assets), cardinality(matched_companies)
FROM risk_intel_cves WHERE cve_id = $1`, cveID).
		Scan(&assetCount, &companyCount); err != nil {
		t.Fatal(err)
	}
	if assetCount != 0 || companyCount != 0 {
		t.Fatalf("zero-match compatibility arrays = %d/%d, want empty", assetCount, companyCount)
	}
}

func TestRiskCalendarV1OrdersPaginatesAndKeepsTodayIndependentOfSelection(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_calendar_v1"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	ctx := context.Background()
	store := d.RiskCalendar()
	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("risk-v1-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Companies().DeleteCompany(companyID) //nolint:errcheck
	assetID := seedTreeAsset(t, d, "service", map[string]any{
		"company_id": companyID, "domain": "risk-v1.example",
		"root_domain": "risk-v1.example", "service_type": "http",
	})
	defer d.Exec(`DELETE FROM assets WHERE id = $1`, assetID) //nolint:errcheck
	var refID int64
	if err := d.QueryRowContext(ctx, `
SELECT id FROM asset_refs WHERE plane = 'external' AND local_id = $1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	prefix := fmt.Sprintf("CVE-ORDER-%d-", suffix)
	defer d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id LIKE $1`, prefix+"%") //nolint:errcheck
	type fixture struct {
		suffix    string
		disclosed bool
		kevAdded  bool
		due       time.Time
		matched   bool
		priority  string
	}
	fixtures := []fixture{
		{"A", true, true, today.AddDate(0, 0, -1), true, "cisa_due_passed"},
		{"B", true, true, today.AddDate(0, 0, 2), true, "cisa_due_within_7d"},
		{"C", true, true, today.AddDate(0, 0, 20), true, "matched_kev"},
		{"D", true, false, time.Time{}, true, "matched_intel"},
		{"E", false, true, time.Time{}, false, "unmatched_activity"},
	}
	for _, item := range fixtures {
		cveID := prefix + item.suffix
		write := RiskCVEWrite{CVEID: cveID, Title: item.suffix, Severity: "high", CVSS: 8, Source: "test"}
		if item.disclosed {
			write.DisclosedAt = today.Format("2006-01-02")
		}
		if item.kevAdded {
			write.KEVAddedAt = today.Format("2006-01-02")
		}
		if !item.due.IsZero() {
			write.KEVDueAt = item.due.Format("2006-01-02")
		}
		if err := store.UpsertRiskCVE(ctx, write); err != nil {
			t.Fatal(err)
		}
		matches := []RiskIntelMatch{}
		if item.matched {
			matches = append(matches, RiskIntelMatch{
				AssetRefID: refID, AssetID: assetID, CompanyID: companyID,
				Reasons: []string{"cpe_exact_version"},
			})
		}
		if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", matches); err != nil {
			t.Fatal(err)
		}
	}

	opts := RiskCalendarOptions{
		Today: today, Loc: time.UTC, Timezone: "UTC", AsOf: now.Format(time.RFC3339),
		DueSoonDays: 7, EventLimit: 2, FindingLimit: 20,
	}
	first, err := store.CalendarV1(ctx, 0, today, today, opts)
	if err != nil {
		t.Fatal(err)
	}
	if first.EventTotal != 5 || len(first.Events) != 2 || !first.EventHasMore {
		t.Fatalf("first page total/events/has_more = %d/%d/%v", first.EventTotal, len(first.Events), first.EventHasMore)
	}
	for index, label := range []string{"A", "B"} {
		if first.Events[index].CVEID != prefix+label || first.Events[index].Priority != fixtures[index].priority {
			t.Fatalf("first page event %d = %+v", index, first.Events[index])
		}
		if first.Events[index].EPSS != nil {
			t.Fatalf("unscored EPSS must be nil: %+v", first.Events[index])
		}
	}
	secondOpts := opts
	secondOpts.EventOffset = 2
	second, err := store.CalendarV1(ctx, 0, today, today, secondOpts)
	if err != nil {
		t.Fatal(err)
	}
	for index, label := range []string{"C", "D"} {
		if second.Events[index].CVEID != prefix+label || second.Events[index].Priority != fixtures[index+2].priority {
			t.Fatalf("second page event %d = %+v", index, second.Events[index])
		}
	}
	lastOpts := opts
	lastOpts.EventOffset = 4
	last, err := store.CalendarV1(ctx, 0, today, today, lastOpts)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Events) != 1 || last.Events[0].CVEID != prefix+"E" ||
		last.Events[0].Priority != "unmatched_activity" || last.EventHasMore {
		t.Fatalf("last page = %+v", last.Events)
	}
	if first.CISADuePassed.Count != 1 || first.CISADueSoon.Count != 1 {
		t.Fatalf("due summaries = passed %+v, soon %+v", first.CISADuePassed, first.CISADueSoon)
	}

	previousMonth := today.AddDate(0, -1, 0)
	selected, err := store.CalendarV1(ctx, companyID, previousMonth, previousMonth, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected.Upcoming) != 1 || selected.Upcoming[0].Date != today.AddDate(0, 0, 2).Format("2006-01-02") {
		t.Fatalf("upcoming followed the selected day instead of today: %+v", selected.Upcoming)
	}
}
