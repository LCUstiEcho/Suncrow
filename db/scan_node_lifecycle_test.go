package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanNodeUpgradeCommandLifecycle(t *testing.T) {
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
	token, rt, err := store.CreateRegistrationToken(fmt.Sprintf("upgrade-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("upgrade-inst-%d", suffix)
	node, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: fmt.Sprintf("upgrade-%d", suffix), InstanceID: instance, Version: "v1.0.0",
		Capabilities: json.RawMessage(`{"engines":["subfinder"],"hardware":{"cpu_cores":2}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_nodes WHERE id=$1`, node.ID)
		_, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID)
	})
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + fmt.Sprintf("%064d", 1)
	cmd, created, err := store.QueueScanNodeUpgrade(node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if !created || cmd.Status != scan.NodeCommandPending || cmd.TargetVersion != "v1.1.0" {
		t.Fatalf("queued command = %+v created=%v", cmd, created)
	}
	again, created, err := store.QueueScanNodeUpgrade(node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, "tester")
	if err != nil || created || again.ID != cmd.ID {
		t.Fatalf("idempotent queue = %+v created=%v err=%v", again, created, err)
	}
	current, _ := store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredDraining {
		t.Fatalf("desired state = %s, want draining", current.DesiredState)
	}
	claimed, err := store.ClaimScanNodeCommands(node.ID, instance)
	if err != nil || len(claimed) != 1 || claimed[0].Status != scan.NodeCommandClaimed {
		t.Fatalf("claim = %+v err=%v", claimed, err)
	}
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.1.0",
	}); err != nil {
		t.Fatal(err)
	}
	commands, err := store.ListScanNodeCommands(node.ID, 5)
	if err != nil || len(commands) != 1 || commands[0].Status != scan.NodeCommandSucceeded {
		t.Fatalf("commands after heartbeat = %+v err=%v", commands, err)
	}
	current, _ = store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredActive {
		t.Fatalf("desired state after upgrade = %s, want active", current.DesiredState)
	}
}

func TestScanNodeAlertEpisodes(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.Scans()
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.ListScanNodes(false)
	if err != nil || len(nodes) == 0 {
		t.Fatalf("nodes = %v err=%v", nodes, err)
	}
	id := nodes[0].ID
	_, _ = d.Exec(`DELETE FROM scan_node_alerts WHERE node_id=$1`, id)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_node_alerts WHERE node_id=$1`, id) })
	created, first, err := store.UpsertScanNodeAlert(id, "version_drift", "v1.0.0")
	if err != nil || !created || first.IsZero() {
		t.Fatalf("open alert = %v %v %v", created, first, err)
	}
	created, _, err = store.UpsertScanNodeAlert(id, "version_drift", "v1.0.1")
	if err != nil || created {
		t.Fatalf("refresh alert = %v %v", created, err)
	}
	resolved, err := store.ResolveScanNodeAlert(id, "version_drift")
	if err != nil || !resolved {
		t.Fatalf("resolve alert = %v %v", resolved, err)
	}
	if resolved, err = store.ResolveScanNodeAlert(id, "version_drift"); err != nil || resolved {
		t.Fatalf("second resolve = %v %v", resolved, err)
	}
	created, _, err = store.UpsertScanNodeAlert(id, "version_drift", "v1.1.0")
	if err != nil || !created {
		t.Fatalf("new episode = %v %v", created, err)
	}
}

func TestExpireScanNodeUpgradeRestoresDesiredState(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.Scans()
	suffix := time.Now().UnixNano()
	token, rt, err := store.CreateRegistrationToken(fmt.Sprintf("expire-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("expire-inst-%d", suffix)
	node, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: fmt.Sprintf("expire-%d", suffix), InstanceID: instance, Version: "v1.0.0",
		Capabilities: json.RawMessage(`{"engines":["subfinder"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_nodes WHERE id=$1`, node.ID)
		_, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID)
	})
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + fmt.Sprintf("%064d", 2)
	cmd, _, err := store.QueueScanNodeUpgrade(node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimScanNodeCommands(node.ID, instance); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE scan_node_commands SET claimed_at=now()-interval '20 minutes' WHERE id=$1`, cmd.ID); err != nil {
		t.Fatal(err)
	}
	expired, err := store.ExpireScanNodeCommands(10 * time.Minute)
	if err != nil || len(expired) != 1 || expired[0].Status != scan.NodeCommandFailed {
		t.Fatalf("expired = %+v err=%v", expired, err)
	}
	current, _ := store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredActive {
		t.Fatalf("desired state = %s, want active", current.DesiredState)
	}
}

func TestAutomaticScanNodeUpgradeWaitsForIdleAndRestores(t *testing.T) {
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
	token, rt, err := store.CreateRegistrationToken(fmt.Sprintf("auto-upgrade-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("auto-upgrade-inst-%d", suffix)
	node, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: fmt.Sprintf("auto-upgrade-%d", suffix), InstanceID: instance, Version: "v1.0.0",
		Capabilities: json.RawMessage(`{"engines":["subfinder"],"hardware":{"cpu_cores":2}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_nodes WHERE id=$1`, node.ID)
		_, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID)
	})
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.0.0",
	}); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + fmt.Sprintf("%064d", 3)
	if err := store.EnsureEnginePacks(ScanEngineConfig{
		Image: "ghcr.io/example/suncrow-scan-engine", Digest: digest,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "auto-upgrade-busy", TargetSource: scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":["auto-upgrade-%d.example.com"]}`, suffix)),
		NodePlacement: scan.NodePlacementPinned, PinnedNodeID: &node.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	node, _ = store.GetScanNode(node.ID)
	claims, err := store.ClaimScanWork(node, instance, 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim busy work = %+v err=%v", claims, err)
	}

	cmd, created, err := store.QueueAutomaticScanNodeUpgrade(
		node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, 30*time.Minute)
	if err != nil || created || cmd != nil {
		t.Fatalf("auto upgrade while busy = %+v created=%v err=%v", cmd, created, err)
	}
	current, _ := store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredActive {
		t.Fatalf("busy node desired state = %s, want active", current.DesiredState)
	}
	if _, err := d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}

	cmd, created, err = store.QueueAutomaticScanNodeUpgrade(
		node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, 30*time.Minute)
	if err != nil || !created || cmd == nil {
		t.Fatalf("auto upgrade when idle = %+v created=%v err=%v", cmd, created, err)
	}
	if cmd.RequestedBy != scan.NodeAutoUpgradeRequester {
		t.Fatalf("requested_by = %q", cmd.RequestedBy)
	}
	current, _ = store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredMaintenance {
		t.Fatalf("idle node desired state = %s, want maintenance", current.DesiredState)
	}
	claimed, err := store.ClaimScanNodeCommands(node.ID, instance)
	if err != nil || len(claimed) != 1 || claimed[0].Status != scan.NodeCommandClaimed {
		t.Fatalf("claim auto command = %+v err=%v", claimed, err)
	}
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.1.0",
	}); err != nil {
		t.Fatal(err)
	}
	current, _ = store.GetScanNode(node.ID)
	if current.DesiredState != scan.NodeDesiredActive {
		t.Fatalf("desired state after auto upgrade = %s, want active", current.DesiredState)
	}
	cmd, created, err = store.QueueAutomaticScanNodeUpgrade(
		node.ID, "v1.1.0", "ghcr.io/example/suncrow-scan-engine", digest, 30*time.Minute)
	if err != nil || created || cmd != nil {
		t.Fatalf("cooldown should suppress retry = %+v created=%v err=%v", cmd, created, err)
	}
	cmd, created, err = store.QueueAutomaticScanNodeUpgrade(
		node.ID, "v1.2.0", "ghcr.io/example/suncrow-scan-engine", digest, 30*time.Minute)
	if err != nil || !created || cmd == nil {
		t.Fatalf("a new target version must bypass the old cooldown = %+v created=%v err=%v", cmd, created, err)
	}
	claimed, err = store.ClaimScanNodeCommands(node.ID, instance)
	if err != nil || len(claimed) != 1 || claimed[0].Status != scan.NodeCommandClaimed {
		t.Fatalf("claim v1.2.0 command = %+v err=%v", claimed, err)
	}
	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "v1.2.0",
	}); err != nil {
		t.Fatal(err)
	}
	newDigest := "sha256:" + fmt.Sprintf("%064d", 4)
	cmd, created, err = store.QueueAutomaticScanNodeUpgrade(
		node.ID, "v1.2.0", "ghcr.io/example/suncrow-scan-engine", newDigest, 30*time.Minute)
	if err != nil || !created || cmd == nil {
		t.Fatalf("a rebuilt image with a new digest must bypass the cooldown = %+v created=%v err=%v", cmd, created, err)
	}
}
