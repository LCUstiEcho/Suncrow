package db

import (
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestHeartbeatScanNodeStoresControlPlaneURL(t *testing.T) {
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
	instance := fmt.Sprintf("endpoint-%d", time.Now().UnixNano())
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID:      instance,
		Status:          scan.NodeStatusOnline,
		ControlPlaneURL: "https://panel.example.com",
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ControlPlaneURL != "https://panel.example.com" {
		t.Fatalf("control_plane_url = %q", got.ControlPlaneURL)
	}

	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance,
		Status:     scan.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ControlPlaneURL != "https://panel.example.com" {
		t.Fatalf("empty heartbeat cleared control_plane_url: %q", got.ControlPlaneURL)
	}
}
