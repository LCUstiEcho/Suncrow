package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetOverviewCompanyScopeAggregates(t *testing.T) {
	d, assets, companies := testSetup(t)
	defer d.Close()

	stamp := time.Now().UnixNano()
	companyID, _, err := companies.UpsertCompany(fmt.Sprintf("Overview Test %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = companies.DeleteCompany(companyID) }()

	rootID, err := assets.UpsertRootDomain(UpsertRootDomainReq{
		Domain: fmt.Sprintf("overview-%d.example.com", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, rootID)
	if _, err := d.Exec(`
UPDATE assets
SET company_id=$1, primary_source_kind='scan',
    created_at=now() - interval '2 days',
    last_seen=now() - interval '45 days'
WHERE id=$2`, companyID, rootID); err != nil {
		t.Fatal(err)
	}

	hiddenID, err := assets.UpsertRootDomain(UpsertRootDomainReq{
		Domain: fmt.Sprintf("overview-hidden-%d.example.com", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, hiddenID)
	if _, err := d.Exec(`
UPDATE assets
SET company_id=$1, quality='suspicious', quality_reason='invalid_hostname'
WHERE id=$2`, companyID, hiddenID); err != nil {
		t.Fatal(err)
	}

	overview, err := assets.Overview(companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Total != 1 || overview.Assigned != 1 || overview.Unassigned != 0 {
		t.Fatalf("unexpected coverage: %+v", overview)
	}
	if overview.Companies != 1 || overview.NewLast7Days != 1 || overview.StaleLast30Days != 1 {
		t.Fatalf("unexpected freshness/company counts: %+v", overview)
	}
	if overview.ByType["root_domain"] != 1 || overview.BySource["scan"] != 1 {
		t.Fatalf("unexpected distribution: type=%v source=%v", overview.ByType, overview.BySource)
	}
	if len(overview.TopCompanies) != 1 || overview.TopCompanies[0].CompanyID != companyID {
		t.Fatalf("unexpected top companies: %+v", overview.TopCompanies)
	}
}
