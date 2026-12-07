package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

// TestScanPortPipelineSkipsCDNAndReusesObservedPorts covers the port scan
// chain: naabu must not scan a CDN edge address, and nmap must be limited to
// the ports the discovery stage actually observed on each host.
func TestScanPortPipelineSkipsCDNAndReusesObservedPorts(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)
	store := d.Scans()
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
	instance := fmt.Sprintf("port-pipeline-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	local, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}

	const (
		originIP = "192.0.2.10"
		cdnIP    = "198.51.100.7"
	)
	// A previous interrupted run must not leave unique-index conflicts behind.
	if _, err := d.Exec(`DELETE FROM assets WHERE ip = ANY($1::text[])`, marshalStringArray([]string{originIP, cdnIP})); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE ip = ANY($1::text[])`, marshalStringArray([]string{originIP, cdnIP}))
	})
	if _, err := d.Exec(`
INSERT INTO assets(type, ip, open_ports)
VALUES ('ip', $1, ARRAY['{"port":443,"service":"https"}'::jsonb, '{"port":80,"service":"http"}'::jsonb])`, originIP); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO assets(type, ip, cdn_name) VALUES ('service', $1, 'cloudflare')`, cdnIP); err != nil {
		t.Fatal(err)
	}

	definition := `{
  "version": 1,
  "stages": [
    {"id":"ports","stage":"ports","engine":"naabu","input":"ip","batch_size":10,"params":{"top_ports":"1000","skip_cdn":true}},
    {"id":"services","stage":"services","engine":"nmap","depends_on":["ports"],"input":"ip","batch_size":10}
  ]
}`
	var profileID int64
	name := fmt.Sprintf("test-port-pipeline-%d", time.Now().UnixNano())
	if err := d.QueryRow(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1, 1, 'test', $2::jsonb, true) RETURNING id`, name, definition).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_jobs WHERE profile_id = $1`, profileID)
		_, _ = d.Exec(`DELETE FROM scan_profiles WHERE id = $1`, profileID)
	})

	job, err := store.CreateScanJob(CreateScanJobReq{
		Name:          name,
		ProfileID:     profileID,
		TargetSource:  scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"ips":[%q,%q]}`, originIP, cdnIP)),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}

	var portInputs struct {
		Targets []string `json:"targets"`
	}
	var portRaw []byte
	if err := d.QueryRow(`SELECT inputs FROM scan_work_items WHERE job_id=$1 AND engine='naabu'`, job.ID).
		Scan(&portRaw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(portRaw, &portInputs); err != nil {
		t.Fatal(err)
	}
	if len(portInputs.Targets) != 1 || portInputs.Targets[0] != originIP {
		t.Fatalf("naabu targets = %v, want only %s", portInputs.Targets, originIP)
	}

	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.Engine != "naabu" {
		t.Fatalf("claims = %+v, want naabu", claims)
	}
	portWork := claims[0].WorkItem
	obs, _ := json.Marshal(scan.ObservationPayload{Asset: &ingest.Asset{Type: "ip", IP: originIP}})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: portWork.ID, LeaseEpoch: portWork.LeaseEpoch, NodeInstanceID: instance,
		Engine: "naabu", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "ip", AssetKey: originIP, ObservedAt: time.Now().UTC(), Data: obs, RecordHash: "hash-port",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var serviceInputs struct {
		Targets []string          `json:"targets"`
		Ports   map[string]string `json:"ports"`
	}
	var serviceRaw []byte
	if err := d.QueryRow(`SELECT inputs FROM scan_work_items WHERE job_id=$1 AND engine='nmap'`, job.ID).
		Scan(&serviceRaw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(serviceRaw, &serviceInputs); err != nil {
		t.Fatal(err)
	}
	if len(serviceInputs.Targets) != 1 || serviceInputs.Targets[0] != originIP {
		t.Fatalf("nmap targets = %v, want only %s", serviceInputs.Targets, originIP)
	}
	if got := serviceInputs.Ports[originIP]; got != "80,443" {
		t.Fatalf("nmap ports for %s = %q, want 80,443", originIP, got)
	}
}

// TestScanStageEmptyDependencyDoesNotFallBackToScope guards the regression
// where a discovery stage with no observations caused the dependent port stage
// to scan the entire original scope again.
func TestScanStageEmptyDependencyDoesNotFallBackToScope(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)
	store := d.Scans()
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
	instance := fmt.Sprintf("empty-dependency-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	local, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}

	definition := `{
  "version": 1,
  "stages": [
    {"id":"discovery","stage":"discovery","engine":"subfinder","input":"root_domain","batch_size":1},
    {"id":"ports","stage":"ports","engine":"naabu","depends_on":["discovery"],"input":"ip","batch_size":10}
  ]
}`
	var profileID int64
	name := fmt.Sprintf("test-empty-dependency-%d", time.Now().UnixNano())
	if err := d.QueryRow(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1, 1, 'test', $2::jsonb, true) RETURNING id`, name, definition).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_jobs WHERE profile_id = $1`, profileID)
		_, _ = d.Exec(`DELETE FROM scan_profiles WHERE id = $1`, profileID)
	})

	job, err := store.CreateScanJob(CreateScanJobReq{
		Name:          name,
		ProfileID:     profileID,
		TargetSource:  scan.TargetSourceManual,
		Scope:         json.RawMessage(`{"root_domains":["empty-dep.example.com"],"ips":["192.0.2.55"]}`),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.Engine != "subfinder" {
		t.Fatalf("claims = %+v, want subfinder", claims)
	}
	discovery := claims[0].WorkItem
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: discovery.ID, LeaseEpoch: discovery.LeaseEpoch, NodeInstanceID: instance,
		Engine: "subfinder", Status: scan.RunStatusSucceeded,
	}); err != nil {
		t.Fatal(err)
	}
	var naabuCount int
	if err := d.QueryRow(`SELECT count(*) FROM scan_work_items WHERE job_id=$1 AND engine='naabu'`, job.ID).Scan(&naabuCount); err != nil {
		t.Fatal(err)
	}
	if naabuCount != 0 {
		t.Fatalf("naabu work items = %d, want 0 after empty discovery", naabuCount)
	}
	var stepState string
	if err := d.QueryRow(`
SELECT s.state FROM scan_steps s WHERE s.job_id=$1 AND s.stage='ports'`, job.ID).Scan(&stepState); err != nil {
		t.Fatal(err)
	}
	if stepState != scan.StepStatusSkipped {
		t.Fatalf("ports step state = %q, want skipped", stepState)
	}
}
