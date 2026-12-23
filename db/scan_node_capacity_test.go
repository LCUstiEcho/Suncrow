package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanNodeAutoConcurrencyFollowsHardwareTelemetry(t *testing.T) {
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
	token, rt, err := store.CreateRegistrationToken(fmt.Sprintf("capacity-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("capacity-inst-%d", suffix)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_nodes WHERE name=$1`, fmt.Sprintf("capacity-%d", suffix))
		_, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID)
	})

	caps := func(cores, memTotal, diskFree uint64, mode string, maxConcurrency int) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{
			"engines": ["subfinder"],
			"max_concurrency": %d,
			"concurrency_mode": %q,
			"hardware": {
				"cpu_cores": %d,
				"mem_total_bytes": %d,
				"disk_free_bytes": %d,
				"interfaces": [{"name":"eth0","state":"up","addresses":["10.0.0.2/24"]}]
			}
		}`, maxConcurrency, mode, cores, memTotal, diskFree))
	}

	node, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name:         fmt.Sprintf("capacity-%d", suffix),
		InstanceID:   instance,
		Version:      "v1.0.0",
		Capabilities: caps(4, 4067987456, 47909752832, scan.ConcurrencyModeAuto, 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	if node.MaxConcurrency != 2 {
		t.Fatalf("registered max_concurrency = %d, want 2 for a 4c/3.8GiB auto node", node.MaxConcurrency)
	}

	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID:   instance,
		Status:       scan.NodeStatusOnline,
		Version:      "v1.0.0",
		Capabilities: caps(8, 17179869184, 107374182400, scan.ConcurrencyModeAuto, 1),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetScanNode(node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxConcurrency != 7 {
		t.Fatalf("auto max_concurrency after heartbeat = %d, want 7 for 8c/16GiB", got.MaxConcurrency)
	}

	if _, err := store.HeartbeatScanNode(node.ID, scan.NodeHeartbeatRequest{
		InstanceID:   instance,
		Status:       scan.NodeStatusOnline,
		Version:      "v1.0.0",
		Capabilities: caps(8, 17179869184, 107374182400, scan.ConcurrencyModeFixed, 5),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetScanNode(node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxConcurrency != 5 {
		t.Fatalf("fixed max_concurrency = %d, want the operator value 5", got.MaxConcurrency)
	}
}
