package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestDiffScanJobAssetsUsesLatestObservations(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	baseJobID, baseRunID := createScanDiffFixture(t, d, fmt.Sprintf("diff-base-%d", suffix))
	currentJobID, currentRunID := createScanDiffFixture(t, d, fmt.Sprintf("diff-current-%d", suffix))

	baseTime := time.Now().UTC().Add(-time.Hour)
	insertObservation := func(jobID, runID int64, key, kind, hash string, at time.Time, data string) {
		t.Helper()
		if _, err := d.Exec(`
INSERT INTO scan_observations(job_id, run_id, kind, asset_key, observed_at, data, record_hash)
VALUES($1,$2,$3,$4,$5,$6::jsonb,$7)`,
			jobID, runID, kind, key, at, data, hash); err != nil {
			t.Fatalf("insert observation %s: %v", hash, err)
		}
	}

	// The older same-asset row must lose to the newer one for both jobs.
	insertObservation(baseJobID, baseRunID, "same.example", "subdomain", "base-same-old", baseTime, `{"value":1}`)
	insertObservation(baseJobID, baseRunID, "same.example", "subdomain", "base-same-new", baseTime.Add(10*time.Minute), `{"value":2}`)
	insertObservation(currentJobID, currentRunID, "same.example", "subdomain", "current-same-old", baseTime, `{"value":9}`)
	insertObservation(currentJobID, currentRunID, "same.example", "subdomain", "current-same-new", baseTime.Add(20*time.Minute), `{"value":2}`)

	insertObservation(baseJobID, baseRunID, "removed.example", "subdomain", "base-removed", baseTime, `{"value":3}`)
	insertObservation(currentJobID, currentRunID, "added.example", "service", "current-added", baseTime, `{"value":4}`)
	insertObservation(baseJobID, baseRunID, "changed.example", "subdomain", "base-changed", baseTime, `{"value":5}`)
	insertObservation(currentJobID, currentRunID, "changed.example", "service", "current-changed", baseTime, `{"value":6}`)

	diff, err := d.Scans().DiffScanJobAssets(currentJobID, baseJobID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Added != 1 || diff.Changed != 1 || diff.Removed != 1 || diff.Total != 3 {
		t.Fatalf("counts = %+v", diff)
	}
	if diff.Truncated || len(diff.Items) != 3 {
		t.Fatalf("items = %+v", diff.Items)
	}

	wantOrder := []struct {
		key    string
		change string
	}{
		{"added.example", "added"},
		{"changed.example", "changed"},
		{"removed.example", "removed"},
	}
	for i, want := range wantOrder {
		item := diff.Items[i]
		if item.AssetKey != want.key || item.Change != want.change {
			t.Fatalf("item[%d] = %+v, want %+v", i, item, want)
		}
	}
	if diff.Items[1].Base == nil || diff.Items[1].Current == nil {
		t.Fatalf("changed item lost one side: %+v", diff.Items[1])
	}
	if diff.Items[1].Base.Kind != "subdomain" || diff.Items[1].Current.Kind != "service" {
		t.Fatalf("changed kinds = %+v", diff.Items[1])
	}
	if diff.Items[1].ChangesTotal != 2 || len(diff.Items[1].Changes) != 2 || diff.Items[1].ChangesTruncated {
		t.Fatalf("changed fields = %+v", diff.Items[1])
	}
	if diff.Items[1].Changes[0].Field != "asset_kind" ||
		diff.Items[1].Changes[0].Before != "subdomain" ||
		diff.Items[1].Changes[0].After != "service" {
		t.Fatalf("kind change = %+v", diff.Items[1].Changes[0])
	}
	if diff.Items[1].Changes[1].Field != "value" ||
		diff.Items[1].Changes[1].Before != "5" ||
		diff.Items[1].Changes[1].After != "6" {
		t.Fatalf("value change = %+v", diff.Items[1].Changes[1])
	}
	var data map[string]int
	if err := json.Unmarshal(diff.Items[1].Current.Data, &data); err != nil || data["value"] != 6 {
		t.Fatalf("changed current data = %s (%v)", diff.Items[1].Current.Data, err)
	}
}

func TestDiffScanJobAssetsFilteredAndBoundedFields(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	baseJobID, baseRunID := createScanDiffFixture(t, d, fmt.Sprintf("diff-filter-base-%d", suffix))
	currentJobID, currentRunID := createScanDiffFixture(t, d, fmt.Sprintf("diff-filter-current-%d", suffix))
	now := time.Now().UTC()
	insertObservation := func(jobID, runID int64, key, hash string, data map[string]any) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`
INSERT INTO scan_observations(job_id, run_id, kind, asset_key, observed_at, data, record_hash)
VALUES($1,$2,'service',$3,$4,$5::jsonb,$6)`,
			jobID, runID, key, now, string(raw), hash); err != nil {
			t.Fatalf("insert observation %s: %v", hash, err)
		}
	}

	insertObservation(baseJobID, baseRunID, "value.example", "filter-base-value", map[string]any{
		"value": 1, "stable": "same",
	})
	insertObservation(currentJobID, currentRunID, "value.example", "filter-current-value", map[string]any{
		"value": 2, "stable": "same",
	})
	insertObservation(baseJobID, baseRunID, "extra.example", "filter-base-extra", map[string]any{
		"value": 1,
	})
	insertObservation(currentJobID, currentRunID, "extra.example", "filter-current-extra", map[string]any{
		"value": 1, "extra": "new",
	})
	insertObservation(baseJobID, baseRunID, "removed.example", "filter-base-removed", map[string]any{"value": 1})
	insertObservation(currentJobID, currentRunID, "added.example", "filter-current-added", map[string]any{"value": 1})

	manyBase := map[string]any{}
	manyCurrent := map[string]any{}
	for i := 0; i < scanDiffMaxFields+2; i++ {
		key := fmt.Sprintf("field_%02d", i)
		manyBase[key] = i
		manyCurrent[key] = i + 1
	}
	insertObservation(baseJobID, baseRunID, "many.example", "filter-base-many", manyBase)
	insertObservation(currentJobID, currentRunID, "many.example", "filter-current-many", manyCurrent)

	insertObservation(baseJobID, baseRunID, "headers.example", "filter-base-headers", map[string]any{
		"response_headers": map[string]any{"Set-Cookie": []string{"old-session"}},
	})
	insertObservation(currentJobID, currentRunID, "headers.example", "filter-current-headers", map[string]any{
		"response_headers": map[string]any{"Set-Cookie": []string{"new-session"}},
	})

	diff, err := d.Scans().DiffScanJobAssetsFiltered(currentJobID, baseJobID, 100, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if diff.Added != 1 || diff.Changed != 4 || diff.Removed != 1 || diff.Total != 6 || diff.Matched != 6 {
		t.Fatalf("all diff counts = %+v", diff)
	}
	if len(diff.Fields) != scanDiffMaxFields+5 {
		t.Fatalf("fields = %v", diff.Fields)
	}
	items := map[string]scan.AssetDiffItem{}
	for _, item := range diff.Items {
		items[item.AssetKey] = item
	}
	if many := items["many.example"]; many.ChangesTotal != scanDiffMaxFields+2 ||
		len(many.Changes) != scanDiffMaxFields || !many.ChangesTruncated {
		t.Fatalf("bounded changes = %+v", many)
	}
	if headers := items["headers.example"]; len(headers.Changes) != 1 ||
		headers.Changes[0].Before != "[redacted]" ||
		headers.Changes[0].After != "[redacted]" {
		t.Fatalf("sensitive changes = %+v", headers.Changes)
	}

	diff, err = d.Scans().DiffScanJobAssetsFiltered(currentJobID, baseJobID, 100, "added", "")
	if err != nil {
		t.Fatal(err)
	}
	if diff.Matched != 1 || len(diff.Items) != 1 || diff.Items[0].AssetKey != "added.example" {
		t.Fatalf("added filter = %+v", diff)
	}
	if diff.Added != 1 || diff.Changed != 4 || diff.Removed != 1 || diff.Total != 6 {
		t.Fatalf("added filter changed complete counts = %+v", diff)
	}

	diff, err = d.Scans().DiffScanJobAssetsFiltered(currentJobID, baseJobID, 100, "", "extra")
	if err != nil {
		t.Fatal(err)
	}
	if diff.Matched != 1 || len(diff.Items) != 1 || diff.Items[0].AssetKey != "extra.example" {
		t.Fatalf("field filter = %+v", diff)
	}
	if diff.Field != "extra" || len(diff.Fields) != scanDiffMaxFields+5 {
		t.Fatalf("field filter metadata = %+v", diff)
	}

	diff, err = d.Scans().DiffScanJobAssetsFiltered(currentJobID, baseJobID, 100, "", "missing")
	if err != nil {
		t.Fatal(err)
	}
	if diff.Matched != 0 || len(diff.Items) != 0 || diff.Truncated {
		t.Fatalf("missing field filter = %+v", diff)
	}
}

func createScanDiffFixture(t *testing.T, d *DB, name string) (jobID, runID int64) {
	t.Helper()
	if err := d.QueryRow(`
INSERT INTO scan_jobs(name,status,origin,target_source,scope_snapshot)
VALUES($1,'completed','manual','manual','{"root_domains":["example.com"]}'::jsonb)
RETURNING id`, name).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })

	var stepID, workItemID int64
	if err := d.QueryRow(`INSERT INTO scan_steps(job_id,stage,ordinal,state) VALUES($1,'websites',1,'done') RETURNING id`, jobID).
		Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
INSERT INTO scan_work_items(job_id,step_id,engine,input_key,inputs,state)
VALUES($1,$2,'httpx',$3,'{"host":"example.com"}'::jsonb,'succeeded')
RETURNING id`, jobID, stepID, name).Scan(&workItemID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
INSERT INTO scan_runs(work_item_id,node_instance_id,lease_epoch,engine,status)
VALUES($1,'diff-test',1,'httpx','succeeded')
RETURNING id`, workItemID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	return jobID, runID
}
