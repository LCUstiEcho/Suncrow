package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestScanRegistrationTokenLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)
	store := d.Scans()
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	suffix := time.Now().UnixNano()
	hint := fmt.Sprintf("enroll-%d", suffix)
	token, rt, err := store.CreateRegistrationToken(hint, json.RawMessage(`{"pool":"ci"}`), time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID) })
	if raw, _ := json.Marshal(rt); string(raw) != "" && json.Valid(raw) {
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		if _, leaked := out["token_hash"]; leaked {
			t.Fatalf("registration token hash serialized: %s", raw)
		}
	}
	if err := store.ValidateRegistrationToken(token); err != nil {
		t.Fatalf("fresh token invalid: %v", err)
	}

	nodeName := fmt.Sprintf("remote-%d", suffix)
	node, nodeToken, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: nodeName, InstanceID: fmt.Sprintf("inst-%d", suffix), Version: "test",
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DecommissionScanNode(node.ID, "test cleanup") })
	if node.Kind != scan.NodeKindRemote || !node.Deletable {
		t.Fatalf("registered node = %+v", node)
	}
	if string(node.Labels) != `{"pool": "ci"}` {
		t.Fatalf("token labels not applied: %s", node.Labels)
	}
	if _, err := store.AuthenticateScanNode(nodeToken); err != nil {
		t.Fatalf("node token invalid: %v", err)
	}
	rotatedToken, err := store.RotateScanNodeToken(node.ID, "test rotation")
	if err != nil {
		t.Fatalf("rotate node token: %v", err)
	}
	if rotatedToken == nodeToken {
		t.Fatal("rotated token was not changed")
	}
	if _, err := store.AuthenticateScanNode(nodeToken); !errors.Is(err, ErrScanNodeNotFound) {
		t.Fatalf("old token after rotation err = %v", err)
	}
	if _, err := store.AuthenticateScanNode(rotatedToken); err != nil {
		t.Fatalf("rotated token invalid: %v", err)
	}
	if _, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: nodeName + "-again", InstanceID: fmt.Sprintf("inst2-%d", suffix),
	}); !errors.Is(err, ErrScanRegistrationToken) {
		t.Fatalf("second use err = %v, want ErrScanRegistrationToken", err)
	}

	revoked, revokedRT, err := store.CreateRegistrationToken(hint+"-revoked", nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, revokedRT.ID) })
	if err := store.RevokeRegistrationToken(revokedRT.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RegisterScanNode(revoked, scan.NodeRegisterRequest{
		Name: nodeName + "-revoked", InstanceID: fmt.Sprintf("inst3-%d", suffix),
	}); !errors.Is(err, ErrScanRegistrationToken) {
		t.Fatalf("revoked token err = %v", err)
	}

	expired, expiredRT, err := store.CreateRegistrationToken(hint+"-expired", nil, 10*time.Millisecond, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, expiredRT.ID) })
	time.Sleep(30 * time.Millisecond)
	if err := store.ValidateRegistrationToken(expired); !errors.Is(err, ErrScanRegistrationToken) {
		t.Fatalf("expired token err = %v", err)
	}

	activeOnly, activeRT, err := store.CreateRegistrationToken(hint+"-active", nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, activeRT.ID) })
	if err := store.DeleteRegistrationToken(activeRT.ID); !errors.Is(err, ErrScanRegistrationTokenActive) {
		t.Fatalf("delete active token err = %v, want ErrScanRegistrationTokenActive", err)
	}
	for name, id := range map[string]int64{"used": rt.ID, "revoked": revokedRT.ID, "expired": expiredRT.ID} {
		if err := store.DeleteRegistrationToken(id); err != nil {
			t.Fatalf("delete %s token: %v", name, err)
		}
	}
	if _, err := store.GetRegistrationToken(rt.ID); !errors.Is(err, ErrScanRegistrationToken) {
		t.Fatalf("deleted token still readable: %v", err)
	}
	if err := store.ValidateRegistrationToken(activeOnly); err != nil {
		t.Fatalf("active token should remain valid: %v", err)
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
	if err := store.DecommissionScanNode(local.ID, "test"); err == nil || err.Error() != "local_node_protected" {
		t.Fatalf("local decommission err = %v", err)
	}
	if _, err := store.RotateScanNodeToken(local.ID, "test"); err == nil || err.Error() != "local_node_protected" {
		t.Fatalf("local token rotation err = %v", err)
	}
}

func TestScanNodeInstanceSupersedeAndStaleResult(t *testing.T) {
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
	nodes, _ := store.ListScanNodes(false)
	var local *scan.Node
	for i := range nodes {
		if nodes[i].Kind == scan.NodeKindLocal {
			local = &nodes[i]
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	oldInstance := fmt.Sprintf("old-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: oldInstance, Status: scan.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "supersede-test", TargetSource: scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":["supersede-%d.example.com"]}`, time.Now().UnixNano())),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	local, _ = store.GetScanNode(local.ID)
	claims, err := store.ClaimScanWork(local, oldInstance, 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %v %+v", err, claims)
	}
	item := claims[0].WorkItem

	newInstance := fmt.Sprintf("new-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: newInstance, Status: scan.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	requeued, err := store.GetScanWorkItem(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requeued.State != scan.WorkItemStatusPending || requeued.LeaseNodeID != nil || requeued.LeaseInstanceID != "" {
		t.Fatalf("work item after supersede = %+v, want pending with the old lease cleared", requeued)
	}
	if requeued.Attempt != item.Attempt {
		t.Fatalf("requeue changed attempt: %d -> %d", item.Attempt, requeued.Attempt)
	}
	var lostRuns int
	if err := d.QueryRow(`SELECT count(*) FROM scan_runs WHERE work_item_id=$1 AND status='lost'`, item.ID).Scan(&lostRuns); err != nil {
		t.Fatal(err)
	}
	if lostRuns != 1 {
		t.Fatalf("lost runs after supersede = %d, want 1", lostRuns)
	}
	if _, err := store.NodeWorkHeartbeat(local.ID, oldInstance, item.ID); !errors.Is(err, ErrScanLeaseStale) {
		t.Fatalf("old heartbeat err = %v, want ErrScanLeaseStale once the supersede released its lease", err)
	}
	_, err = store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch, NodeInstanceID: oldInstance,
		Engine: item.Engine, Status: scan.RunStatusSucceeded,
	})
	if !errors.Is(err, ErrScanLeaseStale) {
		t.Fatalf("old result err = %v, want ErrScanLeaseStale", err)
	}
	events, err := store.ListScanNodeEvents(local.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	var superseded, rejected bool
	for _, ev := range events {
		switch ev.Event {
		case "instance_superseded":
			superseded = true
		case "stale_result_rejected":
			rejected = true
		}
	}
	if !superseded || !rejected {
		t.Fatalf("node events missing supersede/rejection: %+v", events)
	}
	if _, err := d.Exec(`UPDATE scan_work_items SET not_before=now()-interval '1 second' WHERE id=$1`, item.ID); err != nil {
		t.Fatal(err)
	}
	retry, err := store.ClaimScanWork(local, newInstance, 1)
	if err != nil || len(retry) != 1 || retry[0].WorkItem.ID != item.ID {
		t.Fatalf("replacement instance should claim the requeued item: %v %+v", err, retry)
	}
	if retry[0].WorkItem.Attempt != item.Attempt+1 {
		t.Fatalf("requeued attempt = %d, want %d", retry[0].WorkItem.Attempt, item.Attempt+1)
	}
}

func TestScanClaimHonorsNodeEngineCapabilities(t *testing.T) {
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
	nodes, _ := store.ListScanNodes(false)
	var local *scan.Node
	for i := range nodes {
		if nodes[i].Kind == scan.NodeKindLocal {
			local = &nodes[i]
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	instance := fmt.Sprintf("caps-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	root := fmt.Sprintf("caps-%d.example.com", time.Now().UnixNano())
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "caps-test", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)), NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	local, _ = store.GetScanNode(local.ID)
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil || len(claims) != 1 || claims[0].WorkItem.Engine != "subfinder" {
		t.Fatalf("first claim: %v %+v", err, claims)
	}
	item := claims[0].WorkItem
	sub := "www." + root
	data, _ := json.Marshal(scan.ObservationPayload{Asset: &ingest.Asset{Type: "subdomain", Domain: sub}})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch, NodeInstanceID: instance,
		Engine: "subfinder", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "subdomain", AssetKey: sub, ObservedAt: time.Now().UTC(), Data: data, RecordHash: "caps-sub",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	local, _ = store.GetScanNode(local.ID)
	claims, err = store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 0 {
		t.Fatalf("node without httpx claimed %+v", claims)
	}
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(`{"engines":["subfinder","httpx","nuclei"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	local, _ = store.GetScanNode(local.ID)
	claims, err = store.ClaimScanWork(local, instance, 1)
	if err != nil || len(claims) != 1 || claims[0].WorkItem.Engine != "httpx" {
		t.Fatalf("claim after capability update: %v %+v", err, claims)
	}
}

func TestScanClaimRemoteRequiresPinnedEnginePack(t *testing.T) {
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
		Image: "suncrow-scan-engine:test", Digest: "local-dev", AllowUnpinned: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	token, tokenRecord, err := store.CreateRegistrationToken(
		fmt.Sprintf("pinned-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, tokenRecord.ID) })
	remote, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name:         fmt.Sprintf("remote-pinned-%d", suffix),
		InstanceID:   fmt.Sprintf("remote-inst-%d", suffix),
		Version:      "test",
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DecommissionScanNode(remote.ID, "test cleanup") })

	remoteInstance := fmt.Sprintf("remote-live-%d", suffix)
	if _, err := store.HeartbeatScanNode(remote.ID, scan.NodeHeartbeatRequest{
		InstanceID: remoteInstance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	localNodes, err := store.ListScanNodes(false)
	if err != nil {
		t.Fatal(err)
	}
	var local *scan.Node
	for i := range localNodes {
		if localNodes[i].Kind == scan.NodeKindLocal {
			local = &localNodes[i]
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	localInstance := fmt.Sprintf("local-live-%d", suffix)
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: localInstance, Status: scan.NodeStatusOnline,
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	}); err != nil {
		t.Fatal(err)
	}

	autoJob, err := store.CreateScanJob(CreateScanJobReq{
		Name: "unpinned-auto", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(fmt.Sprintf(
			`{"root_domains":["pinned-%d.example.com"]}`, suffix)),
		NodePlacement: scan.NodePlacementAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, autoJob.ID) })
	if _, err := store.StartScanJob(autoJob.ID); err != nil {
		t.Fatal(err)
	}
	remote, _ = store.GetScanNode(remote.ID)
	claims, err := store.ClaimScanWork(remote, remoteInstance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 0 {
		t.Fatalf("remote node claimed unpinned work: %+v", claims)
	}

	local, _ = store.GetScanNode(local.ID)
	claims, err = store.ClaimScanWork(local, localInstance, 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("local node should claim unpinned work: %v %+v", err, claims)
	}

	pinnedJob, err := store.CreateScanJob(CreateScanJobReq{
		Name: "unpinned-pinned-node", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(fmt.Sprintf(
			`{"root_domains":["pinned-node-%d.example.com"]}`, suffix)),
		NodePlacement: scan.NodePlacementPinned,
		PinnedNodeID:  &remote.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, pinnedJob.ID) })
	if _, err := store.StartScanJob(pinnedJob.ID); err != nil {
		t.Fatal(err)
	}
	claims, err = store.ClaimScanWork(remote, remoteInstance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 0 {
		t.Fatalf("pinned remote node claimed unpinned work: %+v", claims)
	}

	pinnedDigest := "sha256:" + strings.Repeat("a", 64)
	if err := store.EnsureEnginePacks(ScanEngineConfig{
		Image: "ghcr.io/example/suncrow-scan-engine", Digest: pinnedDigest,
	}); err != nil {
		t.Fatal(err)
	}
	claims, err = store.ClaimScanWork(remote, remoteInstance, 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("pinned remote claim: %v %+v", err, claims)
	}
	if claims[0].EnginePack == nil || claims[0].EnginePack.ImageDigest != pinnedDigest {
		t.Fatalf("claim pack = %+v, want digest %s", claims[0].EnginePack, pinnedDigest)
	}
}
