package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetCollectionRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("collection-%d.example.com", suffix)
	as := d.Assets()
	assetID, err := as.UpsertRootDomain(UpsertRootDomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID)
	})

	ttl := 300
	if err := as.ReplaceAssetDNSRecords(assetID, "enrich", []AssetDNSRecord{
		{Name: domain, RecordType: "A", Value: "192.0.2.10", TTL: &ttl},
		{Name: domain, RecordType: "MX", Value: "10 mail.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := as.UpsertAssetCertificate(AssetCertificate{
		AssetID:           assetID,
		FingerprintSHA256: fmt.Sprintf("fingerprint-%d", suffix),
		Subject:           "CN=" + domain,
		Issuer:            "CN=Test CA",
		Serial:            "1",
		SANs:              []string{domain},
		NotBefore:         time.Now().Add(-time.Hour),
		NotAfter:          time.Now().Add(time.Hour),
		Source:            "tls",
	}); err != nil {
		t.Fatal(err)
	}
	status := 200
	if err := as.UpsertAssetHTTPDetail(AssetHTTPDetail{
		AssetID:         assetID,
		URL:             "https://" + domain,
		FinalURL:        "https://" + domain,
		StatusCode:      &status,
		ContentType:     "text/html",
		Server:          "nginx",
		Headers:         map[string]string{"server": "nginx"},
		SecurityHeaders: map[string]string{"x-frame-options": "DENY"},
		TLS:             map[string]any{"version": "TLS 1.3"},
		BodySHA256:      "abc",
		Source:          "enrich",
	}); err != nil {
		t.Fatal(err)
	}
	if err := as.UpsertAssetService(AssetServiceDetail{
		AssetID:     assetID,
		Port:        443,
		Protocol:    "tcp",
		ServiceName: "https",
		Product:     "nginx",
		Version:     "1.25",
		CPE:         []string{"cpe:/a:nginx:nginx:1.25"},
	}); err != nil {
		t.Fatal(err)
	}
	identities := []AssetIdentity{
		{
			Kind:   "asn",
			Key:    "origin",
			Value:  "64500",
			Data:   map[string]any{"prefix": "192.0.2.0/24"},
			Source: "team-cymru",
		},
		{
			Kind:   "organization",
			Key:    "asn:64500",
			Value:  "Example Network",
			Data:   map[string]any{"asn": "64500"},
			Source: "team-cymru",
		},
	}
	if err := as.ReplaceAssetIdentitySet(assetID, identities); err != nil {
		t.Fatal(err)
	}
	if err := as.UpsertAssetRelationship(AssetRelationship{
		FromAssetID: assetID,
		ToKey:       "cdn.example.net",
		Relation:    "cname_to",
		Source:      "dns",
	}); err != nil {
		t.Fatal(err)
	}

	collection, err := as.GetAssetCollection(assetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(collection.DNS) != 2 {
		t.Fatalf("dns = %+v", collection.DNS)
	}
	if len(collection.Certificates) != 1 || collection.Certificates[0].Issuer != "CN=Test CA" {
		t.Fatalf("certificates = %+v", collection.Certificates)
	}
	if collection.HTTP == nil || collection.HTTP.Server != "nginx" || collection.HTTP.StatusCode == nil {
		t.Fatalf("http = %+v", collection.HTTP)
	}
	if len(collection.Services) != 1 || collection.Services[0].Product != "nginx" {
		t.Fatalf("services = %+v", collection.Services)
	}
	if len(collection.Identities) != 2 {
		t.Fatalf("identities = %+v", collection.Identities)
	}
	if err := as.ReplaceAssetIdentitySet(assetID, identities); err != nil {
		t.Fatal(err)
	}
	collection, err = as.GetAssetCollection(assetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(collection.Identities) != 2 {
		t.Fatalf("identities after replace = %+v", collection.Identities)
	}
	if len(collection.Relationships) != 1 || collection.Relationships[0].Relation != "cname_to" {
		t.Fatalf("relationships = %+v", collection.Relationships)
	}

	// A second collection pass replaces only this source's DNS rows.
	if err := as.ReplaceAssetDNSRecords(assetID, "enrich", []AssetDNSRecord{
		{Name: domain, RecordType: "A", Value: "192.0.2.11"},
	}); err != nil {
		t.Fatal(err)
	}
	collection, err = as.GetAssetCollection(assetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(collection.DNS) != 1 || collection.DNS[0].Value != "192.0.2.11" {
		t.Fatalf("dns after replace = %+v", collection.DNS)
	}
}
