package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRiskMatchRulesRoundTripAndReplaceSeparatelyFromCPEs(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_match_rules"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	cveID := fmt.Sprintf("CVE-MATCH-RULES-%d", time.Now().UnixNano())
	defer d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, cveID) //nolint:errcheck

	rules := RiskMatchRuleSet{
		SchemaVersion: 1,
		Configurations: []RiskMatchConfiguration{{
			Operator: "AND",
			Nodes: []RiskMatchNode{{
				Operator: "OR",
				Criteria: []RiskMatchCriterion{{
					Vulnerable:     true,
					CPE:            "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
					VersionEndExcl: "2.0",
				}},
			}},
		}},
	}
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: cveID, Vendor: "acme", Product: "widget",
		CPEs:       []string{"cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*"},
		MatchRules: &rules, Source: "nvd",
	}); err != nil {
		t.Fatalf("upsert rules: %v", err)
	}
	all, err := store.RiskIntelForMatch(ctx)
	if err != nil {
		t.Fatalf("load fingerprints: %v", err)
	}
	found := false
	for _, item := range all {
		if item.CVEID != cveID {
			continue
		}
		found = true
		if !item.MatchRulesPresent || !sourceContainsRiskSource(item.Source, "nvd") {
			t.Fatalf("rule provenance = present:%v source:%q", item.MatchRulesPresent, item.Source)
		}
		if len(item.MatchRules.Configurations) != 1 ||
			item.MatchRules.Configurations[0].Operator != "AND" ||
			item.MatchRules.Configurations[0].Nodes[0].Criteria[0].VersionEndExcl != "2.0" {
			t.Fatalf("round-tripped rules = %#v", item.MatchRules)
		}
	}
	if !found {
		t.Fatal("CVE missing from RiskIntelForMatch")
	}

	// A KEV merge gives no new NVD rule set and must retain the existing one.
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: cveID, KEVAddedAt: "2026-12-26", Source: "kev",
	}); err != nil {
		t.Fatalf("merge KEV metadata: %v", err)
	}
	var raw string
	if err := d.QueryRow(`SELECT match_rules::text FROM risk_intel_cves WHERE cve_id=$1`, cveID).Scan(&raw); err != nil {
		t.Fatalf("read retained rules: %v", err)
	}
	if raw == "" || raw == "null" {
		t.Fatalf("KEV merge erased NVD rules: %q", raw)
	}

	empty := RiskMatchRuleSet{SchemaVersion: 1}
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: cveID, MatchRules: &empty, Source: "nvd",
	}); err != nil {
		t.Fatalf("clear NVD rules: %v", err)
	}
	if err := d.QueryRow(`SELECT match_rules::text FROM risk_intel_cves WHERE cve_id=$1`, cveID).Scan(&raw); err != nil {
		t.Fatalf("read cleared rules: %v", err)
	}
	if raw == "" || raw == "null" {
		t.Fatalf("explicit empty NVD rule set was not persisted: %q", raw)
	}

	legacyID := fmt.Sprintf("CVE-LEGACY-RULES-%d", time.Now().UnixNano())
	defer d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, legacyID) //nolint:errcheck
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: legacyID, Vendor: "legacy", Product: "widget",
		CPEs: []string{"cpe:2.3:a:legacy:widget:1.0:*:*:*:*:*:*:*"}, Source: "nvd",
	}); err != nil {
		t.Fatalf("insert legacy CVE: %v", err)
	}
	needs, err := store.RiskIntelNeedsMatchRules(ctx, 1000)
	if err != nil {
		t.Fatalf("list rule backfill candidates: %v", err)
	}
	found = false
	for _, id := range needs {
		if id == legacyID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("legacy NVD row missing from rule backfill candidates: %v", needs)
	}
}

func sourceContainsRiskSource(source, want string) bool {
	for _, part := range strings.Split(source, ",") {
		if strings.TrimSpace(part) == want {
			return true
		}
	}
	return false
}
