package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestImportTrafficAssets(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	name := fmt.Sprintf("traffic-import-%d", time.Now().UnixNano())
	companyID, _, err := d.Companies().UpsertCompany(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })

	result, err := d.ImportTrafficAssets(context.Background(), ImportTrafficAssetsReq{
		CompanyID: companyID,
		Hosts: []TrafficAssetHost{
			{Host: "app.example.com", Services: []TrafficAssetService{
				{URL: "https://app.example.com/login", StatusCode: 200},
				{URL: "https://app.example.com/login", StatusCode: 200},
			}},
			{Host: "203.0.113.9:8443"},
		},
	})
	if err != nil {
		t.Fatalf("ImportTrafficAssets: %v", err)
	}
	if result.Hosts != 2 || result.Services != 2 {
		t.Fatalf("result = %+v, want 2 hosts and 2 services", result)
	}

	var assets int
	if err := d.QueryRow(`SELECT count(*) FROM assets WHERE company_id=$1`, companyID).Scan(&assets); err != nil {
		t.Fatal(err)
	}
	if assets == 0 {
		t.Fatal("no assets attributed to the company")
	}
	var provenance int
	if err := d.QueryRow(`
SELECT count(*) FROM asset_provenance p
JOIN assets a ON a.id = p.asset_id
WHERE a.company_id=$1 AND p.source_kind='traffic'`, companyID).Scan(&provenance); err != nil {
		t.Fatal(err)
	}
	if provenance == 0 {
		t.Fatal("expected traffic provenance")
	}
}
