package db

import "testing"

// TestUpsertHTTPServiceRecordsSubdomain ensures a URL observation promotes its
// DNS host to a first-class subdomain asset. Passive URL sources, FOFA imports
// and crawls can all see a host that subfinder never listed; without this the
// Subdomain tab and asset families disagree with the Service tab.
func TestUpsertHTTPServiceRecordsSubdomain(t *testing.T) {
	d, av2, _ := testSetup(t)
	defer d.Close()

	const (
		root = "svc-derive-test.dev"
		host = "scan-only.svc-derive-test.dev"
		url  = "https://scan-only.svc-derive-test.dev/"
	)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE url = $1 OR domain IN ($2, $3) OR bound_domains @> ARRAY[$2]::text[]`, url, host, root)
	})

	if _, err := av2.UpsertHTTPService(UpsertHTTPServiceReq{
		URL: url, IP: "203.0.113.219", TaskID: 9911,
	}); err != nil {
		t.Fatal(err)
	}

	var id int64
	if err := d.QueryRow(`SELECT id FROM assets WHERE type='subdomain' AND domain=$1`, host).Scan(&id); err != nil {
		t.Fatalf("subdomain asset missing: %v", err)
	}
	if id <= 0 {
		t.Fatalf("subdomain id = %d", id)
	}
	var rootID int64
	if err := d.QueryRow(`SELECT id FROM assets WHERE type='root_domain' AND domain=$1`, root).Scan(&rootID); err != nil {
		t.Fatalf("root domain asset missing: %v", err)
	}
}

func TestReviewQuality(t *testing.T) {
	d, av2, _ := testSetup(t)
	defer d.Close()

	id, err := av2.UpsertIP(UpsertIPReq{IP: "203.0.113.220"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, id) })

	if _, err := d.Exec(`UPDATE assets SET quality='suspicious', quality_reason='invalid_ip' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	updated, err := av2.ReviewQuality([]int64{id, id, 0, -1}, AssetQualityOK)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}
	var quality, reason string
	if err := d.QueryRow(`SELECT quality, COALESCE(quality_reason,'') FROM assets WHERE id=$1`, id).
		Scan(&quality, &reason); err != nil {
		t.Fatal(err)
	}
	if quality != AssetQualityOK || reason != "" {
		t.Fatalf("quality = %q reason = %q", quality, reason)
	}

	if _, err := av2.ReviewQuality([]int64{id}, AssetQualitySuspicious); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT quality, quality_reason FROM assets WHERE id=$1`, id).
		Scan(&quality, &reason); err != nil {
		t.Fatal(err)
	}
	if quality != AssetQualitySuspicious || reason != "manual" {
		t.Fatalf("quality = %q reason = %q", quality, reason)
	}

	if _, err := av2.ReviewQuality(nil, AssetQualityOK); err == nil {
		t.Fatal("expected an error for an empty id list")
	}
	if _, err := av2.ReviewQuality([]int64{id}, "unknown"); err == nil {
		t.Fatal("expected an error for an unknown quality")
	}
}
