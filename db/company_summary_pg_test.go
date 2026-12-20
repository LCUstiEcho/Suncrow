package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCompanyDecisionSummaryUsesOneVersionedReadModel(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_decision_summary"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "decision-summary")
	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("decision-%d.test", stamp)
	if _, _, invalid, errs := d.Companies().AddScope(companyID, []string{root}, "", true); len(errs) > 0 || invalid > 0 {
		t.Fatalf("add company scope: invalid=%d errors=%v", invalid, errs)
	}
	insertAsset := func(label string) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $1, $2, 'ok')`, label+"."+root, companyID); err != nil {
			t.Fatalf("insert asset %s: %v", label, err)
		}
	}
	insertAsset("one")
	insertAsset("two")

	hostKey := fmt.Sprintf("decision-host-%d", stamp)
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", hostKey, hostKey)
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, missing_fields)
VALUES ($1, $2, $3, $3, 'unknown', $4::text[])`, hostRef, scope.ID, hostKey,
		marshalStringArray([]string{"fqdn", "os"})); err != nil {
		t.Fatalf("insert intranet host: %v", err)
	}

	beforeVersion, err := d.CurrentDataVersion(context.Background())
	if err != nil {
		t.Fatalf("read data version: %v", err)
	}
	summary, err := d.CompanyDecisionSummary(context.Background(), companyID, 30)
	if err != nil {
		t.Fatalf("company decision summary: %v", err)
	}
	if summary.DataVersion < beforeVersion {
		t.Fatalf("summary data version = %d, want >= %d", summary.DataVersion, beforeVersion)
	}
	if summary.Coverage.Assets.External != 2 || summary.Coverage.Assets.Intranet != 1 {
		t.Fatalf("coverage asset counts = %+v", summary.Coverage.Assets)
	}
	if summary.Coverage.GapTotal != 1 {
		t.Fatalf("gap total = %d, want 1", summary.Coverage.GapTotal)
	}
	if summary.RecentChanges.HasBaseline || summary.RecentChanges.Reason != "no_comparable_snapshots" {
		t.Fatalf("recent changes without baseline = %+v", summary.RecentChanges)
	}
	if summary.SourceHealth.ScopeRuleCount == 0 || !summary.SourceHealth.ScopeReady {
		t.Fatalf("scope health = %+v, want ready company scope", summary.SourceHealth)
	}
	if summary.SourceHealth.Authorizations.Current {
		t.Fatal("company without an authorization row must not report current authorization")
	}

	if _, err := d.Assets().CreateCompanyAssetSnapshot(companyID, "tester", "baseline"); err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	summary, err = d.CompanyDecisionSummary(context.Background(), companyID, 30)
	if err != nil {
		t.Fatalf("summary with one snapshot: %v", err)
	}
	if summary.RecentChanges.HasBaseline {
		t.Fatal("one snapshot is not a comparable baseline")
	}

	insertAsset("three")
	if _, err := d.Assets().CreateCompanyAssetSnapshot(companyID, "tester", "second"); err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	summary, err = d.CompanyDecisionSummary(context.Background(), companyID, 30)
	if err != nil {
		t.Fatalf("summary with two snapshots: %v", err)
	}
	if !summary.RecentChanges.HasBaseline || summary.RecentChanges.AssetDelta.External != 1 ||
		summary.RecentChanges.AssetDelta.Total != 1 {
		t.Fatalf("recent change delta = %+v", summary.RecentChanges)
	}
	afterVersion, err := d.CurrentDataVersion(context.Background())
	if err != nil {
		t.Fatalf("read data version after mutations: %v", err)
	}
	if afterVersion <= beforeVersion {
		t.Fatalf("data version did not advance: before=%d after=%d", beforeVersion, afterVersion)
	}
}
