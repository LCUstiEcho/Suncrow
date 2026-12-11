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

func TestTrafficEndpointURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://Example.com:8443/api/users/42?id=7", "https://example.com:8443/api/users/{id}"},
		{"http://example.com", "http://example.com/"},
		{"https://example.com/a/550e8400-e29b-41d4-a716-446655440000", "https://example.com/a/{uuid}"},
	}
	for _, tc := range cases {
		got, err := TrafficEndpointURL(tc.raw)
		if err != nil {
			t.Fatalf("TrafficEndpointURL(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("TrafficEndpointURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if _, err := TrafficEndpointURL("ftp://example.com/a"); err == nil {
		t.Error("expected unsupported scheme error")
	}
}

func TestMaskParamValueIfSensitive(t *testing.T) {
	if got := MaskParamValueIfSensitive("access_token", "abc"); got != "***" {
		t.Errorf("access_token = %q", got)
	}
	if got := MaskParamValueIfSensitive("q", "hello"); got != "hello" {
		t.Errorf("q = %q", got)
	}
}

func TestImportTrafficAssetsEndpointsAndParams(t *testing.T) {
	d, _, cs := testSetup(t)
	defer d.Close()

	seed := time.Now().UnixNano()
	companyID, _, err := cs.UpsertCompany(fmt.Sprintf("traffic-import-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	host := fmt.Sprintf("traffic-%d.com", seed)
	rawURL := "https://" + host + "/api/users/42?id=7&token=abc"

	result, err := d.ImportTrafficAssets(context.Background(), ImportTrafficAssetsReq{
		CompanyID:        companyID,
		IncludeEndpoints: true,
		Hosts: []TrafficAssetHost{{
			Host: host,
			Services: []TrafficAssetService{{
				URL:        rawURL,
				Method:     "POST",
				StatusCode: 200,
				Params: []map[string]any{{
					"location": "body",
					"name":     "username",
					"value":    "alice",
					"type":     "string",
				}},
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM assets WHERE domain = $1 OR root_domain = $1`, host)
	if result.Hosts != 1 || result.Services != 1 || result.Endpoints != 1 {
		t.Fatalf("unexpected counts: %+v", result)
	}
	if result.Parameters != 3 {
		t.Fatalf("want 3 parameters (id, token, username), got %d", result.Parameters)
	}

	var (
		method  string
		url     string
		company int64
	)
	err = d.QueryRow(`SELECT method, url, company_id FROM assets WHERE type='endpoint' AND domain=$1`, host).
		Scan(&method, &url, &company)
	if err != nil {
		t.Fatal(err)
	}
	if method != "POST" {
		t.Errorf("method = %q", method)
	}
	if url != "https://"+host+"/api/users/{id}" {
		t.Errorf("url = %q", url)
	}
	if company != companyID {
		t.Errorf("company = %d, want %d", company, companyID)
	}

	var tokenValue string
	err = d.QueryRow(`SELECT elem->>'value' FROM assets, unnest(params) elem
WHERE type='endpoint' AND domain=$1 AND elem->>'name'='token'`, host).Scan(&tokenValue)
	if err != nil {
		t.Fatal(err)
	}
	if tokenValue != "***" {
		t.Errorf("token value = %q, want masked", tokenValue)
	}
}
