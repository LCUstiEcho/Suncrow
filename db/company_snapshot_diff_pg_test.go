package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCompanySnapshotEntityDiffTracksStructuredChanges(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_snapshot_diff"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, scope := mergeTestCompany(t, d, "snapshot-diff")
	stamp := time.Now().UnixNano()
	root := fmt.Sprintf("snapshot-%d.test", stamp)
	insertExternal := func(label string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $2, $3, 'ok') RETURNING id`, label+"."+root, root, companyID).Scan(&id); err != nil {
			t.Fatalf("insert asset %s: %v", label, err)
		}
		return id
	}
	firstAsset := insertExternal("one")
	first, err := d.Assets().CreateCompanyAssetSnapshot(companyID, "tester", "baseline")
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}

	insertExternal("two")
	if _, err := d.Exec(`UPDATE assets SET quality='suspicious', quality_reason='fixture' WHERE id=$1`, firstAsset); err != nil {
		t.Fatalf("mark first asset suspicious: %v", err)
	}
	hostKey := fmt.Sprintf("snapshot-host-%d", stamp)
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", hostKey, hostKey)
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, missing_fields)
VALUES ($1, $2, $3, $3, 'unknown', $4::text[])`, hostRef, scope.ID, hostKey,
		marshalStringArray([]string{"fqdn"})); err != nil {
		t.Fatalf("insert intranet host: %v", err)
	}
	second, err := d.Assets().CreateCompanyAssetSnapshot(companyID, "tester", "second")
	if err != nil {
		t.Fatalf("second snapshot: %v", err)
	}

	diff, err := d.Assets().DiffCompanyAssetSnapshots(context.Background(), companyID, first.ID, second.ID, 100)
	if err != nil {
		t.Fatalf("diff snapshots: %v", err)
	}
	if !diff.Available {
		t.Fatalf("diff unavailable: %s", diff.Reason)
	}
	if diff.Counts["added"] < 2 {
		t.Fatalf("added count = %d, want at least 2 (new external asset and intranet host): %+v", diff.Counts["added"], diff.Counts)
	}
	if diff.Counts["coverage_changed"] < 1 {
		t.Fatalf("coverage_changed count = %d, want the suspicious quality change: %+v", diff.Counts["coverage_changed"], diff.Counts)
	}
	if diff.Total != len(diff.Items) {
		t.Fatalf("total = %d, items = %d", diff.Total, len(diff.Items))
	}

	summary, err := d.CompanyDecisionSummary(context.Background(), companyID, 30)
	if err != nil {
		t.Fatalf("company decision summary: %v", err)
	}
	if !summary.RecentChanges.HasBaseline {
		t.Fatalf("summary should see a comparable baseline: %+v", summary.RecentChanges)
	}
	if len(summary.RecentChanges.ChangedItems) == 0 || summary.RecentChanges.ChangeCounts["added"] < 2 {
		t.Fatalf("summary recent changes did not reuse the structured diff: %+v", summary.RecentChanges.ChangeCounts)
	}
}
