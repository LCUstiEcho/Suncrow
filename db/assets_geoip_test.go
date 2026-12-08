package db

import (
	"context"
	"testing"
)

type fakeCountryResolver map[string]string

func (f fakeCountryResolver) CountryCode(ip string) string { return f[ip] }

func readCountryCode(t *testing.T, d *DB, id int64) string {
	t.Helper()
	var code string
	if err := d.QueryRow(`SELECT country_code FROM assets WHERE id = $1`, id).Scan(&code); err != nil {
		t.Fatalf("read country_code: %v", err)
	}
	return code
}

func TestGeoIPCountryEnrichmentOnUpsertAndFacets(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	const ip = "198.51.100.207"
	id, err := assets.UpsertIP(UpsertIPReq{IP: ip, TaskID: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)

	// Clear residue so a rerun exercises the enrichment path, not a stale row.
	if _, err := d.Exec(`UPDATE assets SET country_code = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	d.SetCountryResolver(fakeCountryResolver{ip: "cn"})
	if _, err := assets.UpsertIP(UpsertIPReq{IP: ip, TaskID: 1}); err != nil {
		t.Fatal(err)
	}
	if got := readCountryCode(t, d, id); got != "CN" {
		t.Fatalf("country_code = %q, want CN", got)
	}

	// A lookup miss must not erase a code that was already resolved.
	d.SetCountryResolver(fakeCountryResolver{})
	if _, err := assets.UpsertIP(UpsertIPReq{IP: ip, TaskID: 1}); err != nil {
		t.Fatal(err)
	}
	if got := readCountryCode(t, d, id); got != "CN" {
		t.Fatalf("country_code after miss = %q, want CN", got)
	}

	facets, err := assets.FacetCounts("ip", 0, 12)
	if err != nil {
		t.Fatal(err)
	}
	if !facets.GeoIPConfigured {
		t.Fatal("geoip_configured = false, want true")
	}
	var countryCount int
	for _, group := range facets.Groups {
		if group.Key != "country" {
			continue
		}
		for _, value := range group.Values {
			if value.Value == "CN" {
				countryCount = value.Count
			}
		}
	}
	if countryCount < 1 {
		t.Fatalf("country facet = %d, want at least one CN asset", countryCount)
	}
}

func TestUpdateAssetEnrichmentKeepsCountryCodeNotNull(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	id, err := assets.UpsertSubdomain(UpsertSubdomainReq{
		Domain: "null-country.example.com", TaskID: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)

	if _, err := d.Exec(`UPDATE assets SET country_code = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	// A scanner observation without GeoIP data must not turn the NOT NULL
	// column into NULL; this used to fail every subfinder result batch.
	if err := assets.UpdateAssetEnrichment(id, AssetEnrichment{}); err != nil {
		t.Fatalf("update enrichment: %v", err)
	}
	if got := readCountryCode(t, d, id); got != "" {
		t.Fatalf("country_code = %q, want empty string", got)
	}
}

func TestGeoIPBackfillCountryCodes(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	const ip = "198.51.100.208"
	id, err := assets.UpsertIP(UpsertIPReq{IP: ip, TaskID: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)
	if _, err := d.Exec(`UPDATE assets SET country_code = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := readCountryCode(t, d, id); got != "" {
		t.Fatalf("country_code before backfill = %q, want empty", got)
	}

	d.SetCountryResolver(fakeCountryResolver{ip: "DE"})
	updated, err := assets.BackfillCountryCodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if updated < 1 {
		t.Fatalf("backfill updated %d rows, want at least 1", updated)
	}
	if got := readCountryCode(t, d, id); got != "DE" {
		t.Fatalf("country_code after backfill = %q, want DE", got)
	}
}

func TestGeoIPFacetsReportUnconfigured(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	facets, err := assets.FacetCounts("", 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if facets.GeoIPConfigured {
		t.Fatal("geoip_configured = true without a resolver")
	}
}
