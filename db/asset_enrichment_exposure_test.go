package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestAssetEnrichmentExposedAndFilterable(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	stamp := time.Now().UnixNano()
	id, err := assets.UpsertHTTPService(UpsertHTTPServiceReq{
		URL: fmt.Sprintf("https://enrich-%d.example.com/", stamp),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)

	firstSeen := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if err := assets.UpdateAssetEnrichment(id, AssetEnrichment{
		WebServer: "nginx",
		CDNName:   "cloudflare",
		JARM:      "jarm-test",
		Tags:      []string{"prod", "edge"},
		TLS:       json.RawMessage(`{"version":"TLSv1.3"}`),
		FirstSeen: &firstSeen,
	}); err != nil {
		t.Fatal(err)
	}

	// Assets without a favicon (FOFA rows, plain scanner output) must keep the
	// NOT NULL default instead of writing an explicit NULL.
	if err := assets.UpdateAssetEnrichment(id, AssetEnrichment{
		WebServer:  "nginx",
		FaviconURL: "https://enrich.example.com/favicon.ico",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := assets.GetByIDs([]int64{id})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d assets, want 1", len(got))
	}
	a := got[0]
	if a.WebServer != "nginx" || a.CDNName != "cloudflare" || a.JARM != "jarm-test" {
		t.Fatalf("enrichment not exposed: %+v", a)
	}
	if len(a.TLS) == 0 || len(a.Tags) != 2 || a.FirstSeen == "" {
		t.Fatalf("tls/tags/first_seen missing: %+v", a)
	}
	if a.FaviconURL != "https://enrich.example.com/favicon.ico" {
		t.Fatalf("favicon_url = %q", a.FaviconURL)
	}

	facets, err := assets.FacetCounts("service", 0, 12)
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]bool{}
	for _, group := range facets.Groups {
		for _, value := range group.Values {
			if value.Value == "nginx" && group.Key == "web_server" {
				groups["web_server"] = true
			}
			if value.Value == "cloudflare" && group.Key == "cdn_name" {
				groups["cdn_name"] = true
			}
			if value.Value == "jarm-test" && group.Key == "jarm" {
				groups["jarm"] = true
			}
			if value.Value == "prod" && group.Key == "tag" {
				groups["tag"] = true
			}
		}
	}
	for _, key := range []string{"web_server", "cdn_name", "jarm", "tag"} {
		if !groups[key] {
			t.Fatalf("facet %s missing: %+v", key, facets.Groups)
		}
	}

	rows, err := assets.QueryDSL(
		`web_server=="nginx" AND cdn_name=="cloudflare" AND jarm=="jarm-test" AND tag=="prod"`,
		"service", 0, 10, 0,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("DSL returned %d rows, want the enriched asset", len(rows))
	}
}
