package db

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestListAssetScanHistoryFollowsProvenance(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("history-%d.example.com", suffix)
	jobID, runID := createScanDiffFixture(t, d, fmt.Sprintf("history-job-%d", suffix))
	otherJobID, otherRunID := createScanDiffFixture(t, d, fmt.Sprintf("history-other-%d", suffix))

	assetID, err := d.Assets().WithSource(AssetProvenanceInput{
		SourceKind: AssetSourceScan,
		SourceRef:  fmt.Sprintf("scan_job:%d/run:%d", jobID, runID),
		Engine:     "subfinder",
	}).UpsertSubdomain(UpsertSubdomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })

	now := time.Now().UTC()
	insert := func(jobID, runID int64, hash string, at time.Time, data string) {
		t.Helper()
		if _, err := d.Exec(`
INSERT INTO scan_observations(job_id,run_id,kind,asset_key,observed_at,data,record_hash)
VALUES($1,$2,'subdomain',$3,$4,$5::jsonb,$6)`,
			jobID, runID, domain, at, data, hash); err != nil {
			t.Fatal(err)
		}
	}
	insert(jobID, runID, "history-old", now.Add(-time.Hour), `{"value":1}`)
	insert(jobID, runID, "history-new", now, `{"value":2}`)
	insert(otherJobID, otherRunID, "history-unrelated", now, `{"value":3}`)

	items, total, err := d.Assets().ListAssetScanHistory(assetID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("history total=%d items=%+v", total, items)
	}
	if items[0].RecordHash != "history-new" || items[1].RecordHash != "history-old" {
		t.Fatalf("history order = %+v", items)
	}
	if items[0].JobID != jobID || items[0].RunID != runID || items[0].JobName == "" || items[0].Engine != "httpx" {
		t.Fatalf("history linkage = %+v", items[0])
	}

	page, total, err := d.Assets().ListAssetScanHistory(assetID, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(page) != 1 || page[0].RecordHash != "history-old" {
		t.Fatalf("history page total=%d items=%+v", total, page)
	}
	if _, _, err := d.Assets().ListAssetScanHistory(assetID+999999, 100, 0); !errors.Is(err, ErrAssetNotFound) {
		t.Fatalf("missing asset err = %v", err)
	}
}

func TestListAssetScanHistoryMatchesURLSlashVariant(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	host := fmt.Sprintf("history-slash-%d.example.com", suffix)
	jobID, runID := createScanDiffFixture(t, d, fmt.Sprintf("history-slash-job-%d", suffix))
	assetID, err := d.Assets().WithSource(AssetProvenanceInput{
		SourceKind: AssetSourceScan,
		SourceRef:  fmt.Sprintf("scan_job:%d/run:%d", jobID, runID),
		Engine:     "httpx",
	}).UpsertHTTPService(UpsertHTTPServiceReq{URL: "https://" + host})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })

	if _, err := d.Exec(`
INSERT INTO scan_observations(job_id,run_id,kind,asset_key,observed_at,data,record_hash)
VALUES($1,$2,'http_service',$3,now(),'{"status_code":200}'::jsonb,'history-slash')`,
		jobID, runID, "https://"+host+"/"); err != nil {
		t.Fatal(err)
	}

	items, total, err := d.Assets().ListAssetScanHistory(assetID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].RecordHash != "history-slash" {
		t.Fatalf("history total=%d items=%+v", total, items)
	}
}
