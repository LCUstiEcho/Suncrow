package db

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func registerRemoteClaimTestNode(t *testing.T, store *ScanStore, name, capabilities string) (*scan.Node, string) {
	t.Helper()
	suffix := time.Now().UnixNano()
	token, record, err := store.CreateRegistrationToken(
		fmt.Sprintf("%s-%d", name, suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.db.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, record.ID) })
	node, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name:         fmt.Sprintf("%s-%d", name, suffix),
		InstanceID:   fmt.Sprintf("%s-reg-%d", name, suffix),
		Version:      "test",
		Capabilities: json.RawMessage(capabilities),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DecommissionScanNode(node.ID, "test cleanup") })
	instance := fmt.Sprintf("%s-live-%d", name, suffix)
	node, err = store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline,
		Version: "test", Capabilities: json.RawMessage(capabilities),
	})
	if err != nil {
		t.Fatal(err)
	}
	return node, instance
}

func queueRemoteOptimizedTestItems(t *testing.T, store *ScanStore, job *scan.Job, count int) {
	t.Helper()
	if _, err := store.db.Exec(`DELETE FROM scan_work_items WHERE job_id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
INSERT INTO scan_work_items(job_id, step_id, engine, input_key, inputs, params, state, priority)
SELECT $1, s.id, 'subfinder', 'remote-opt-test-' || g::text, '{}'::jsonb, '{}'::jsonb, 'pending', 0
FROM scan_steps s, generate_series(1, $2) AS g
WHERE s.job_id=$1 AND s.ordinal=0`, job.ID, count); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteOptimizedBalancesRemoteNodesAndFallsBackToLocal(t *testing.T) {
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
	if err := store.EnsureEnginePacks(ScanEngineConfig{
		Image:  "ghcr.io/example/suncrow-scan-engine",
		Digest: "sha256:" + strings.Repeat("a", 64),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 4, nil); err != nil {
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
			break
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	localCaps := `{"engines":["subfinder"],"max_concurrency":4}`
	localInstance := fmt.Sprintf("local-opt-%d", time.Now().UnixNano())
	local, err = store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: localInstance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(localCaps),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote1, instance1 := registerRemoteClaimTestNode(t, store, "remote-opt-a", localCaps)
	remote2, instance2 := registerRemoteClaimTestNode(t, store, "remote-opt-b", localCaps)

	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "remote-opt-balance", TargetSource: scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":["opt-%d.example.com"]}`, time.Now().UnixNano())),
		NodePlacement: scan.NodePlacementRemoteOptimized,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	queueRemoteOptimizedTestItems(t, store, job, 12)

	// The local node stays idle while an eligible remote still has capacity.
	if claims, err := store.ClaimScanWork(local, localInstance, 4); err != nil || len(claims) != 0 {
		t.Fatalf("local node should wait for remotes: %v %+v", err, claims)
	}

	// One remote cannot drain the queue while its peer is idle.
	first, err := store.ClaimScanWork(remote1, instance1, 4)
	if err != nil || len(first) != 1 {
		t.Fatalf("remote1 first claim = %d, %v; want 1", len(first), err)
	}
	if again, err := store.ClaimScanWork(remote1, instance1, 4); err != nil || len(again) != 0 {
		t.Fatalf("remote1 second claim = %d, %v; want 0 while peer is idle", len(again), err)
	}
	if second, err := store.ClaimScanWork(remote2, instance2, 4); err != nil || len(second) == 0 || len(second) > 2 {
		t.Fatalf("remote2 first claim = %d, %v; want 1-2 within one balancing quantum", len(second), err)
	}

	// Alternating polls fill both remote capacities evenly.
	for i := 0; i < 20; i++ {
		claimedA, err := store.ClaimScanWork(remote1, instance1, 4)
		if err != nil {
			t.Fatal(err)
		}
		claimedB, err := store.ClaimScanWork(remote2, instance2, 4)
		if err != nil {
			t.Fatal(err)
		}
		if len(claimedA) == 0 && len(claimedB) == 0 {
			break
		}
	}
	workloads, err := store.ScanNodeWorkloads([]int64{remote1.ID, remote2.ID, local.ID})
	if err != nil {
		t.Fatal(err)
	}
	if workloads[remote1.ID].ActiveWorkItems != 4 || workloads[remote2.ID].ActiveWorkItems != 4 {
		t.Fatalf("remote workloads = %+v / %+v; want 4 each",
			workloads[remote1.ID], workloads[remote2.ID])
	}
	if workloads[remote1.ID].ActiveJobs != 1 || workloads[remote1.ID].Running != 0 || workloads[remote1.ID].Leased != 4 {
		t.Fatalf("remote1 workload = %+v", workloads[remote1.ID])
	}
	if workloads[local.ID].ActiveWorkItems != 0 {
		t.Fatalf("local workload before fallback = %+v", workloads[local.ID])
	}

	// Once both remotes are full the local node receives the remaining items.
	localClaims, err := store.ClaimScanWork(local, localInstance, 4)
	if err != nil || len(localClaims) != 4 {
		t.Fatalf("local fallback claim = %d, %v; want 4", len(localClaims), err)
	}

	usageByJob, err := store.ScanJobNodes([]int64{job.ID})
	if err != nil {
		t.Fatal(err)
	}
	usage := usageByJob[job.ID]
	if len(usage) != 3 {
		t.Fatalf("job node usage = %+v; want 3 nodes", usage)
	}
	byID := make(map[int64]scan.JobNodeUsage, len(usage))
	for _, item := range usage {
		byID[item.NodeID] = item
	}
	for _, id := range []int64{remote1.ID, remote2.ID, local.ID} {
		if got := byID[id]; got.Runs != 4 || got.Running != 4 || got.NodeName == "" {
			t.Fatalf("node %d usage = %+v; want 4 running runs", id, got)
		}
	}
	progress, err := store.ScanJobProgress([]int64{job.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(progress[job.ID].Nodes) != 3 {
		t.Fatalf("progress nodes = %+v; want 3", progress[job.ID].Nodes)
	}
}

func TestRemoteOptimizedIgnoresPeersWithoutTheRequiredEngine(t *testing.T) {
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
	if err := store.EnsureEnginePacks(ScanEngineConfig{
		Image:  "ghcr.io/example/suncrow-scan-engine",
		Digest: "sha256:" + strings.Repeat("b", 64),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 4, nil); err != nil {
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
			break
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	subfinderCaps := `{"engines":["subfinder"],"max_concurrency":4}`
	localInstance := fmt.Sprintf("local-opt-engine-%d", time.Now().UnixNano())
	local, err = store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: localInstance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(subfinderCaps),
	})
	if err != nil {
		t.Fatal(err)
	}
	remoteSubfinder, instanceSubfinder := registerRemoteClaimTestNode(t, store, "remote-opt-subfinder", subfinderCaps)
	remoteNuclei, instanceNuclei := registerRemoteClaimTestNode(t, store, "remote-opt-nuclei",
		`{"engines":["nuclei"],"max_concurrency":4}`)

	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "remote-opt-engine", TargetSource: scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":["opt-engine-%d.example.com"]}`, time.Now().UnixNano())),
		NodePlacement: scan.NodePlacementRemoteOptimized,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	queueRemoteOptimizedTestItems(t, store, job, 6)

	if claims, err := store.ClaimScanWork(remoteNuclei, instanceNuclei, 4); err != nil || len(claims) != 0 {
		t.Fatalf("nuclei-only peer claimed subfinder work: %v %+v", err, claims)
	}
	if claims, err := store.ClaimScanWork(local, localInstance, 4); err != nil || len(claims) != 0 {
		t.Fatalf("local node should wait for eligible remote capacity: %v %+v", err, claims)
	}
	claims, err := store.ClaimScanWork(remoteSubfinder, instanceSubfinder, 4)
	if err != nil || len(claims) != 4 {
		t.Fatalf("subfinder remote claim = %d, %v; want 4 despite idle nuclei-only peer", len(claims), err)
	}
	localClaims, err := store.ClaimScanWork(local, localInstance, 4)
	if err != nil || len(localClaims) != 2 {
		t.Fatalf("local fallback claim = %d, %v; want remaining 2", len(localClaims), err)
	}
}
