package db

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestScanResultPartialChunksIngestBeforeFinalBatch(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureEnginePacks(ScanEngineConfig{Image: "suncrow-scan-engine:test", Digest: "local-dev", AllowUnpinned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.ListScanNodes(false)
	if err != nil {
		t.Fatal(err)
	}
	var local *scan.Node
	for i := range nodes {
		if nodes[i].Kind == scan.NodeKindLocal {
			local = &nodes[i]
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	instance := "partial-result-instance"
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	local, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	root := "partial-" + jsonNumber(suffix) + ".example.com"
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name:          "partial-result-test",
		TargetSource:  scan.TargetSourceManual,
		Scope:         json.RawMessage(`{"root_domains":["` + root + `"]}`),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 {
		t.Fatalf("claims = %d, want 1", len(claims))
	}
	item := claims[0].WorkItem

	subdomainObs := func(host, hash string) scan.ScanObservation {
		raw, err := json.Marshal(scan.ObservationPayload{Asset: &ingest.Asset{Type: "subdomain", Domain: host}})
		if err != nil {
			t.Fatal(err)
		}
		return scan.ScanObservation{
			Kind: "subdomain", AssetKey: host, ObservedAt: time.Now().UTC(),
			Data: raw, RecordHash: hash,
		}
	}

	first := subdomainObs("one."+root, "partial-hash-1")
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch, NodeInstanceID: instance,
		Engine: item.Engine, Partial: true,
		Observations: []scan.ScanObservation{first},
	}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := d.QueryRow(`SELECT state FROM scan_work_items WHERE id=$1`, item.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != scan.WorkItemStatusLeased && state != scan.WorkItemStatusRunning {
		t.Fatalf("work item state after partial batch = %q, want leased/running", state)
	}
	var runningRuns int
	if err := d.QueryRow(`SELECT count(*) FROM scan_runs WHERE work_item_id=$1 AND status='running'`, item.ID).Scan(&runningRuns); err != nil {
		t.Fatal(err)
	}
	if runningRuns != 1 {
		t.Fatalf("running runs after partial batch = %d, want 1", runningRuns)
	}
	var jobStatus string
	if err := d.QueryRow(`SELECT status FROM scan_jobs WHERE id=$1`, job.ID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if jobStatus == scan.JobStatusCompleted || jobStatus == scan.JobStatusFailed {
		t.Fatalf("job status after partial batch = %q, must not finalize", jobStatus)
	}

	second := subdomainObs("two."+root, "partial-hash-2")
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch, NodeInstanceID: instance,
		Engine: item.Engine, Partial: true,
		Observations: []scan.ScanObservation{second},
	}); err != nil {
		t.Fatal(err)
	}
	last := subdomainObs("three."+root, "partial-hash-3")
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch, NodeInstanceID: instance,
		Engine: item.Engine, Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{last},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT state FROM scan_work_items WHERE id=$1`, item.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != scan.WorkItemStatusSucceeded {
		t.Fatalf("work item state after final batch = %q, want succeeded", state)
	}
	var observations int
	if err := d.QueryRow(`SELECT count(*) FROM scan_observations WHERE job_id=$1`, job.ID).Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if observations != 3 {
		t.Fatalf("observations = %d, want 3 across chunks", observations)
	}
	var finishedRuns int
	if err := d.QueryRow(`SELECT count(*) FROM scan_runs WHERE work_item_id=$1 AND status='succeeded'`, item.ID).Scan(&finishedRuns); err != nil {
		t.Fatal(err)
	}
	if finishedRuns != 1 {
		t.Fatalf("finished runs = %d, want 1", finishedRuns)
	}
}

func jsonNumber(v int64) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
