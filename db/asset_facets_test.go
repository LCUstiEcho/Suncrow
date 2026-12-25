package db

import "testing"

func TestFacetCountsGroupsHTTPServiceDimensions(t *testing.T) {
	d, av2, _ := testSetup(t)
	defer d.Close()

	status := 204
	id, err := av2.UpsertHTTPService(UpsertHTTPServiceReq{
		URL:          "https://facet-counts.example.com:8443/login",
		Technologies: []string{"nginx", "React"},
		StatusCode:   &status,
		TaskID:       1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)

	facets, err := av2.FacetCounts("service", 0, 12)
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]map[string]int{}
	for _, group := range facets.Groups {
		values := map[string]int{}
		for _, value := range group.Values {
			values[value.Value] = value.Count
		}
		groups[group.Key] = values
	}

	if groups["technology"]["nginx"] < 1 || groups["technology"]["React"] < 1 {
		t.Fatalf("technology facets = %v, want nginx and React", groups["technology"])
	}
	if groups["port"]["8443"] < 1 {
		t.Fatalf("port facets = %v, want 8443", groups["port"])
	}
	if groups["status_code"]["204"] < 1 {
		t.Fatalf("status_code facets = %v, want 204", groups["status_code"])
	}
	if len(groups["service_name"]) == 0 {
		t.Fatal("service_name facet is empty")
	}
	if groups["root_domain"]["example.com"] < 1 {
		t.Fatalf("root_domain facets = %v, want example.com", groups["root_domain"])
	}

	ipFacets, err := av2.FacetCounts("ip", 0, 12)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range ipFacets.Groups {
		if group.Key == "root_domain" {
			t.Fatalf("ip facets unexpectedly include root_domain: %+v", group)
		}
	}

	limited, err := av2.FacetCounts("service", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range limited.Groups {
		if len(group.Values) > 1 {
			t.Fatalf("group %s returned %d values with limit 1", group.Key, len(group.Values))
		}
	}
}
