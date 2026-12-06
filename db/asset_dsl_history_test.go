package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetDSLHistoryFields(t *testing.T) {
	d, assets, _ := testSetup(t)
	defer d.Close()

	suffix := time.Now().UnixNano()
	id, err := assets.UpsertHTTPService(UpsertHTTPServiceReq{
		URL: fmt.Sprintf("https://dsl-history-%d.example.com/", suffix),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)

	firstSeen := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	if err := assets.UpdateAssetEnrichment(id, AssetEnrichment{FirstSeen: &firstSeen}); err != nil {
		t.Fatal(err)
	}
	jobID, runID := createScanDiffFixture(t, d, fmt.Sprintf("dsl-history-job-%d", suffix))
	if err := assets.RecordAssetProvenance(id, AssetProvenanceInput{
		SourceKind: AssetSourceScan,
		SourceRef:  fmt.Sprintf("scan_job:%d/run:%d", jobID, runID),
		Engine:     "httpx",
	}); err != nil {
		t.Fatal(err)
	}

	today := time.Now().UTC().Format("2006-01-02")
	queries := []string{
		"first_seen<=" + today,
		"last_seen>=" + today,
		fmt.Sprintf("scan_job_id==%d", jobID),
	}
	for _, query := range queries {
		got, err := assets.QueryDSL(query, "service", 0, 20, 0)
		if err != nil {
			t.Fatalf("QueryDSL(%q): %v", query, err)
		}
		found := false
		for _, asset := range got {
			if asset.ID == id {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("QueryDSL(%q) did not return asset %d: %+v", query, id, got)
		}
	}
	if got, err := assets.QueryDSL(fmt.Sprintf("scan_job_id==%d", jobID+999999), "service", 0, 20, 0); err != nil {
		t.Fatal(err)
	} else {
		for _, asset := range got {
			if asset.ID == id {
				t.Fatalf("unrelated scan job matched asset %d", id)
			}
		}
	}
	if err := ValidateDSL("first_seen=not-a-date"); err == nil {
		t.Fatal("invalid date should fail validation")
	}
}
