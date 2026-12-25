package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

type riskTriageFixture struct {
	companyID int64
	assetID   int64
	refID     int64
	cveID     string
	matchID   int64
}

func newRiskTriageFixture(t *testing.T, d *DB, suffix string) riskTriageFixture {
	t.Helper()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("risk-triage-%s-%d", suffix, stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, fmt.Sprintf("CVE-2099-%s-%d", suffix, stamp))
		_, _ = d.Companies().DeleteCompanyWithAssets(companyID, true)
	})
	host := fmt.Sprintf("%s-%d.risk-triage.example", suffix, stamp)
	assetID := seedTreeAsset(t, d, "service", map[string]any{
		"company_id": companyID, "domain": host, "root_domain": "risk-triage.example",
		"url": "https://" + host, "port": 443, "service_type": "http",
	})
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs
		WHERE plane='external' AND local_id=$1 AND kind='service'`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	cveID := fmt.Sprintf("CVE-2099-%s-%d", suffix, stamp)
	store := d.RiskCalendar()
	if err := store.UpsertRiskCVE(context.Background(), RiskCVEWrite{
		CVEID: cveID, Title: "Synthetic risk triage issue", Description: "test evidence",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.8,
		KEVAddedAt: time.Now().UTC().Format("2006-01-02"), Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceRiskCVEMatches(context.Background(), cveID, "test-v1", []RiskIntelMatch{{
		AssetRefID: refID, AssetID: assetID, CompanyID: companyID, Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	var matchID int64
	if err := d.QueryRow(`SELECT id FROM risk_intel_matches WHERE cve_id=$1 AND asset_ref_id=$2`, cveID, refID).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	return riskTriageFixture{companyID: companyID, assetID: assetID, refID: refID, cveID: cveID, matchID: matchID}
}

func TestRiskTriageQueueKeepsHumanStateAcrossRematchAndAuditsTransitions(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_triage"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "queue")
	store := d.RiskCalendar()
	ctx := context.Background()

	page, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("queue total=%d items=%d", page.Total, len(page.Items))
	}
	item := page.Items[0]
	if item.CVEID != f.cveID || item.AssetRefID != f.refID || item.TriageState != "pending_review" ||
		item.EvidenceLevel != "fingerprint_matched" || item.ExploitabilityState != "not_tested" {
		t.Fatalf("initial item = %+v", item)
	}

	ignored, err := store.TransitionTriage(ctx, f.matchID, item.Revision, "ignored", "not deployed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ignored.TriageState != "ignored" || ignored.Revision != item.Revision+1 {
		t.Fatalf("ignored = %+v", ignored)
	}
	if _, err := store.TransitionTriage(ctx, f.matchID, item.Revision, "closed", "stale revision", nil); err != ErrRiskRevisionConflict {
		t.Fatalf("stale revision error = %v", err)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, f.cveID, "test-v2", []RiskIntelMatch{{
		AssetRefID: f.refID, AssetID: f.assetID, CompanyID: f.companyID, Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	page, err = store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, State: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].TriageState != "ignored" || page.Items[0].MatcherVersion != "test-v2" {
		t.Fatalf("state after rematch = %+v", page)
	}
	detail, err := store.GetMatch(ctx, f.matchID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.History) != 1 || detail.History[0].FromTriageState != "pending_review" || detail.History[0].ToTriageState != "ignored" || detail.History[0].Reason != "not deployed" {
		t.Fatalf("audit history = %+v", detail.History)
	}
}

func TestRiskMatchStrengthDerivationAndFilters(t *testing.T) {
	cases := []struct {
		name    string
		reasons []string
		want    string
	}{
		{"exact", []string{"product_token_fallback", "cpe_exact_version"}, RiskMatchStrengthStrong},
		{"wildcard", []string{"product_token_fallback", "cpe_product_wildcard"}, RiskMatchStrengthMedium},
		{"product fingerprint", []string{"product_name_fingerprint"}, RiskMatchStrengthMedium},
		{"weak", []string{"product_token_fallback"}, RiskMatchStrengthWeak},
		{"unknown", []string{"future_reason"}, RiskMatchStrengthUnknown},
	}
	for _, tc := range cases {
		if got := RiskMatchStrengthFromReasons(tc.reasons); got != tc.want {
			t.Fatalf("%s: got %s want %s", tc.name, got, tc.want)
		}
	}

	d, err := Open(scratchDSN(t, "risk_strength"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "strength")
	store := d.RiskCalendar()
	ctx := context.Background()
	page, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID})
	if err != nil || len(page.Items) != 1 || page.Items[0].MatchStrength != RiskMatchStrengthStrong {
		t.Fatalf("initial page=%+v err=%v", page, err)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, f.cveID, "test-fingerprint", []RiskIntelMatch{{
		AssetRefID: f.refID, AssetID: f.assetID, CompanyID: f.companyID,
		Reasons: []string{"product_name_fingerprint"},
	}}); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, Strength: "reliable"})
	if err != nil || fingerprint.Total != 1 || fingerprint.Items[0].MatchStrength != RiskMatchStrengthMedium {
		t.Fatalf("fingerprint page=%+v err=%v", fingerprint, err)
	}
	if fingerprint.StrengthCounts[RiskMatchStrengthMedium] != 1 {
		t.Fatalf("fingerprint strength counts=%v", fingerprint.StrengthCounts)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, f.cveID, "test-weak", []RiskIntelMatch{{
		AssetRefID: f.refID, AssetID: f.assetID, CompanyID: f.companyID,
		Reasons: []string{"product_token_fallback"},
	}}); err != nil {
		t.Fatal(err)
	}
	reliable, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, Strength: "reliable"})
	if err != nil || reliable.Total != 0 {
		t.Fatalf("reliable total=%d err=%v", reliable.Total, err)
	}
	if reliable.StrengthCounts[RiskMatchStrengthWeak] != 1 {
		t.Fatalf("reliable strength counts=%v", reliable.StrengthCounts)
	}
	weak, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: f.companyID, Strength: RiskMatchStrengthWeak})
	if err != nil || weak.Total != 1 || weak.Items[0].MatchStrength != RiskMatchStrengthWeak {
		t.Fatalf("weak page=%+v err=%v", weak, err)
	}
	summary, err := store.RiskReviewSummary(ctx, f.companyID)
	if err != nil || summary.MatchStrengthCounts[RiskMatchStrengthWeak] != 1 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
}

func TestRiskIntelForMatchSkipsEmptyCVEsWithoutActiveMatches(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_match_candidates"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "match-candidates")
	store := d.RiskCalendar()
	ctx := context.Background()
	stamp := time.Now().UnixNano()
	emptyID := fmt.Sprintf("CVE-2099-empty-%d", stamp)
	usableID := fmt.Sprintf("CVE-2099-usable-%d", stamp)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id = $1`, emptyID)
		_, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id = $1`, usableID)
	})
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: emptyID, Title: "No usable fingerprint", Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: usableID, Title: "Usable fingerprint", Vendor: "Acme", Product: "Widget", Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE risk_intel_cves SET vendor = '', product = '', cpes = '{}' WHERE cve_id = $1`, f.cveID); err != nil {
		t.Fatal(err)
	}

	candidates, err := store.RiskIntelForMatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		found[candidate.CVEID] = true
	}
	if !found[f.cveID] {
		t.Fatal("CVE with an active match must remain in the rematch set so stale matches can be cleared")
	}
	if !found[usableID] {
		t.Fatal("CVE with a vendor/product fingerprint must be included in the rematch set")
	}
	if found[emptyID] {
		t.Fatal("CVE without a fingerprint or active match must not enter the rematch set")
	}
}

func TestRiskQueueCountsInactiveIndependentlyOfSelectedState(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_inactive_counts"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "inactive-counts")
	store := d.RiskCalendar()
	ctx := context.Background()

	if err := store.ReplaceRiskCVEMatches(ctx, f.cveID, "test-v2", []RiskIntelMatch{}); err != nil {
		t.Fatal(err)
	}

	pending, err := store.ListQueue(ctx, RiskIntelQueueFilter{
		CompanyID: f.companyID,
		State:     "pending_review",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pending.Total != 0 || pending.Counts["pending_review"] != 0 || pending.Counts["inactive"] != 1 {
		t.Fatalf("pending counts = total:%d counts:%v, want pending=0 inactive=1", pending.Total, pending.Counts)
	}

	inactive, err := store.ListQueue(ctx, RiskIntelQueueFilter{
		CompanyID: f.companyID,
		State:     "inactive",
	})
	if err != nil {
		t.Fatal(err)
	}
	if inactive.Total != 1 || len(inactive.Items) != 1 || inactive.Items[0].Active {
		t.Fatalf("inactive page = %+v", inactive)
	}
	if inactive.Counts["inactive"] != 1 || inactive.Counts["pending_review"] != 0 {
		t.Fatalf("inactive counts = %v, want inactive=1 pending_review=0", inactive.Counts)
	}
}

func TestRiskQueueFiltersBySeverityKEVAndEPSS(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_filters"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "filters")
	store := d.RiskCalendar()
	ctx := context.Background()

	if err := store.SetRiskCVEEPSS(ctx, f.cveID, 0.72, 0.95); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		filter RiskIntelQueueFilter
		want   int
	}{
		{"severity match", RiskIntelQueueFilter{CompanyID: f.companyID, Severity: "high"}, 1},
		{"severity mismatch", RiskIntelQueueFilter{CompanyID: f.companyID, Severity: "critical"}, 0},
		{"kev only", RiskIntelQueueFilter{CompanyID: f.companyID, KEVOnly: true}, 1},
		{"epss above threshold", RiskIntelQueueFilter{CompanyID: f.companyID, MinEPSS: 0.5}, 1},
		{"epss below threshold", RiskIntelQueueFilter{CompanyID: f.companyID, MinEPSS: 0.9}, 0},
	}
	for _, tc := range cases {
		page, err := store.ListQueue(ctx, tc.filter)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if page.Total != tc.want {
			t.Fatalf("%s: total=%d want %d", tc.name, page.Total, tc.want)
		}
		if tc.want == 1 && (len(page.Items) != 1 || !page.Items[0].EPSSScored ||
			page.Items[0].EPSS < 0.71 || page.Items[0].EPSS > 0.73 || page.Items[0].Severity != "high") {
			t.Fatalf("%s: item = %+v", tc.name, page.Items)
		}
	}

	unscored := fmt.Sprintf("CVE-2099-unscored-%d", time.Now().UnixNano())
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: unscored, Title: "Unscored KEV entry", Product: "Gateway",
		KEVAddedAt: time.Now().UTC().Format("2006-01-02"), Source: "kev",
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, unscored) })
	ids, err := store.RiskIntelKEVNeedsCVSS(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != unscored {
		t.Fatalf("KEV enrichment candidates = %v, want [%s]", ids, unscored)
	}
}

func TestRiskEvidenceAndFindingLinksAreExplicitAndIdempotent(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_links"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "link")
	store := d.RiskCalendar()
	ctx := context.Background()
	detail, err := store.GetMatch(ctx, f.matchID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpdateEvidence(ctx, f.matchID, detail.Match.Revision, RiskIntelEvidenceInput{
		EvidenceLevel: "confirmed_present", ExploitabilityState: "verified",
		ReferenceKind: "finding", ReferenceID: 999999999, Reason: "bad reference",
	}, nil); err != ErrRiskFindingAssetMismatch {
		t.Fatalf("unmatched reference error = %v", err)
	}

	task, err := d.CreateTask("risk finding link", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	findingID, err := d.AddFinding(task.ID, 0, "Risk issue", f.cveID, "high", "finding evidence", "proof", "analyst", []int64{f.assetID})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.UpdateEvidence(ctx, f.matchID, detail.Match.Revision, RiskIntelEvidenceInput{
		EvidenceLevel: "confirmed_present", ExploitabilityState: "verified",
		ReferenceKind: "finding", ReferenceID: findingID, Reason: "component confirmed on host",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if updated.EvidenceLevel != "confirmed_present" || updated.ExploitabilityState != "verified" || updated.Revision != detail.Match.Revision+1 {
		t.Fatalf("updated evidence = %+v", updated)
	}

	link, err := store.LinkFinding(ctx, f.matchID, findingID, "same asset finding", "link-key", nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.LinkFinding(ctx, f.matchID, findingID, "repeat", "link-key", nil)
	if err != nil || again.ID != link.ID {
		t.Fatalf("idempotent link: first=%+v second=%+v err=%v", link, again, err)
	}
	existing, err := store.CreateFindingFromRisk(ctx, f.matchID, task.ID, "must reuse explicit link", "create-key", nil)
	if err != nil || existing.ID != link.ID || existing.FindingID != findingID {
		t.Fatalf("create must reuse already linked finding: %+v err=%v", existing, err)
	}
	var linkEvents int
	if err := d.QueryRow(`SELECT COUNT(*) FROM risk_intel_match_events WHERE match_id=$1 AND event_kind='finding_link'`, f.matchID).Scan(&linkEvents); err != nil || linkEvents != 1 {
		t.Fatalf("link audit count=%d err=%v", linkEvents, err)
	}

	second := newRiskTriageFixture(t, d, "create")
	created, err := store.CreateFindingFromRisk(ctx, second.matchID, task.ID, "convert queue item", "create-idem", nil)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := store.CreateFindingFromRisk(ctx, second.matchID, task.ID, "convert queue item", "create-idem", nil)
	if err != nil || repeat.ID != created.ID || repeat.FindingID != created.FindingID {
		t.Fatalf("create idempotency: first=%+v second=%+v err=%v", created, repeat, err)
	}
	var linkedAssets int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_asset_refs WHERE finding_id=$1 AND asset_ref_id=$2`, created.FindingID, second.refID).Scan(&linkedAssets); err != nil || linkedAssets != 1 {
		t.Fatalf("created finding asset refs=%d err=%v", linkedAssets, err)
	}
}
