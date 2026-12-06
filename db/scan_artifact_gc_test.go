package db

import (
	"fmt"
	"testing"
	"time"
)

func TestPurgeScanArtifactsBefore(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)

	suffix := time.Now().UnixNano()
	jobID, runID := createScanDiffFixture(t, d, fmt.Sprintf("artifact-gc-%d", suffix))
	var workItemID int64
	if err := d.QueryRow(`SELECT id FROM scan_work_items WHERE job_id=$1 LIMIT 1`, jobID).Scan(&workItemID); err != nil {
		t.Fatal(err)
	}
	insert := func(name, hash, path string, createdAt time.Time) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO scan_artifacts(job_id,run_id,work_item_id,kind,filename,content_type,size_bytes,sha256,storage_path,created_at)
VALUES($1,$2,$3,'raw',$4,'text/plain',3,$5,$6,$7) RETURNING id`,
			jobID, runID, workItemID, name, hash, path, createdAt).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	now := time.Now().UTC()
	oldID := insert("old.txt", fmt.Sprintf("old-%d", suffix), "/tmp/old.txt", now.Add(-72*time.Hour))
	freshID := insert("fresh.txt", fmt.Sprintf("fresh-%d", suffix), "/tmp/fresh.txt", now.Add(-time.Hour))

	items, err := d.Scans().PurgeScanArtifactsBefore(now.Add(-24*time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != oldID || items[0].StoragePath != "/tmp/old.txt" {
		t.Fatalf("purged = %+v", items)
	}
	var oldCount, freshCount int
	if err := d.QueryRow(`SELECT count(*) FROM scan_artifacts WHERE id=$1`, oldID).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM scan_artifacts WHERE id=$1`, freshID).Scan(&freshCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 0 || freshCount != 1 {
		t.Fatalf("old=%d fresh=%d", oldCount, freshCount)
	}
}
