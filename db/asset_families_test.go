package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAssetFamilyAggregation(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	seed := time.Now().UnixNano()
	root := fmt.Sprintf("family-%d.example", seed)
	host := "app." + root
	ip := "203.0.113.77"
	boundIP := "203.0.113.78"
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("family-company-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE root_domain=$1 OR domain=$1 OR ip IN ($2,$3)`, root, ip, boundIP)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()

	as := d.Assets()
	if _, err := as.WithSource(AssetProvenanceInput{
		SourceKind: AssetSourceScan, SourceRef: "task:1",
	}).UpsertRootDomain(UpsertRootDomainReq{Domain: root}); err != nil {
		t.Fatal(err)
	}
	if _, err := as.WithSource(AssetProvenanceInput{
		SourceKind: AssetSourceScan, SourceRef: "task:1",
	}).UpsertSubdomain(UpsertSubdomainReq{
		Domain: host, RecordType: "A", RecordValue: []string{ip},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := as.WithSource(AssetProvenanceInput{
		SourceKind: AssetSourceFOFA, SourceRef: "fofa:run:1",
	}).UpsertHTTPService(UpsertHTTPServiceReq{
		URL: "https://" + host, IP: ip, PageTitle: "Family app",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := as.UpsertEndpoint(UpsertEndpointReq{
		URL: "https://" + host + "/login", Method: "GET", IP: ip,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := as.UpsertIP(UpsertIPReq{
		IP: boundIP, BoundDomains: []string{"orphan." + root},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE assets SET company_id=$1, company_source='explicit'
WHERE root_domain=$2 OR domain=$2 OR (type='ip' AND ip IN ($3,$4))`, companyID, root, ip, boundIP); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	families, total, err := as.ListAssetFamilies(ctx, companyID, false, root, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(families) != 1 {
		t.Fatalf("families total=%d items=%+v", total, families)
	}
	family := families[0]
	if family.RootDomain != root || family.RootDomainCount != 1 || family.SubdomainCount != 1 ||
		family.ServiceCount != 1 || family.EndpointCount != 1 || family.IPCount != 2 || family.Total != 4 {
		t.Fatalf("family summary = %+v", family)
	}
	if !slices.Contains(family.Sources, AssetSourceScan) || !slices.Contains(family.Sources, AssetSourceFOFA) {
		t.Fatalf("family sources = %+v", family.Sources)
	}

	detail, err := as.GetAssetFamily(ctx, companyID, false, root, 10)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Total != 4 || detail.Counts["subdomain"] != 1 || detail.IPCount != 2 {
		t.Fatalf("family detail = %+v", detail)
	}
	var sawIP, sawBoundIP bool
	for _, asset := range detail.Assets {
		if asset.Type == "ip" && asset.IP == ip {
			sawIP = true
		}
		if asset.Type == "ip" && asset.IP == boundIP {
			sawBoundIP = true
		}
	}
	if !sawIP || !sawBoundIP {
		t.Fatalf("family assets did not include related IPs: %+v", detail.Assets)
	}
	var sawFOFA, sawScan bool
	for _, source := range detail.Sources {
		if source.SourceKind == AssetSourceFOFA && source.ObservationCount > 0 {
			sawFOFA = true
		}
		if source.SourceKind == AssetSourceScan && source.ObservationCount > 0 {
			sawScan = true
		}
	}
	if !sawFOFA || !sawScan {
		t.Fatalf("family source matrix = %+v", detail.Sources)
	}
}

func TestAssetFamilySearchAndCompanyScope(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	seed := time.Now().UnixNano()
	root := fmt.Sprintf("family-scope-%d.example", seed)
	companyA, _, err := d.Companies().UpsertCompany(fmt.Sprintf("family-a-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	companyB, _, err := d.Companies().UpsertCompany(fmt.Sprintf("family-b-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE root_domain=$1 OR domain=$1`, root)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1 OR id=$2`, companyA, companyB)
	}()
	if _, err := d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: root}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE assets SET company_id=$1, company_source='explicit' WHERE domain=$2`, companyA, root); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	families, total, err := d.Assets().ListAssetFamilies(ctx, companyA, false, strings.ToUpper(root), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(families) != 1 {
		t.Fatalf("search total=%d items=%+v", total, families)
	}
	if _, total, err = d.Assets().ListAssetFamilies(ctx, companyB, false, root, 10, 0); err != nil {
		t.Fatal(err)
	} else if total != 0 {
		t.Fatalf("company scope leaked %d families", total)
	}
}
