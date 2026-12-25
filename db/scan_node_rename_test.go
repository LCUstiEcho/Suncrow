package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestRenameScanNode(t *testing.T) {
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
		}
	}
	if local == nil {
		t.Fatal("local node missing")
	}
	suffix := time.Now().UnixNano()
	token, rt, err := store.CreateRegistrationToken(fmt.Sprintf("rename-%d", suffix), nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	remote, _, err := store.RegisterScanNode(token, scan.NodeRegisterRequest{
		Name: fmt.Sprintf("rename-%d", suffix), InstanceID: fmt.Sprintf("rename-inst-%d", suffix), Version: "v1.0.0",
		Capabilities: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_nodes WHERE id=$1`, remote.ID)
		_, _ = d.Exec(`DELETE FROM scan_node_registration_tokens WHERE id=$1`, rt.ID)
	})
	original := remote.Name
	renamed, err := store.RenameScanNode(remote.ID, "  香港-出口节点  ", "operator renamed node")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "香港-出口节点" {
		t.Fatalf("renamed node name = %q", renamed.Name)
	}
	if renamed.ID != remote.ID || renamed.Kind != scan.NodeKindRemote || renamed.InstanceID != remote.InstanceID {
		t.Fatalf("rename changed node identity: %+v", renamed)
	}
	events, err := store.ListScanNodeEvents(remote.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var renameEvent *scan.NodeEvent
	for i := range events {
		if events[i].Event == "renamed" {
			renameEvent = &events[i]
			break
		}
	}
	if renameEvent == nil {
		t.Fatal("rename event missing")
	}
	var payload struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal(renameEvent.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.From != original || payload.To != "香港-出口节点" {
		t.Fatalf("rename payload = %+v", payload)
	}
	if _, err := store.RenameScanNode(local.ID, "local-renamed", "test"); !errors.Is(err, ErrScanNodeLocalProtected) {
		t.Fatalf("rename local err = %v, want ErrScanNodeLocalProtected", err)
	}
	localAfter, err := store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if localAfter.Name != local.Name {
		t.Fatalf("local node renamed to %q", localAfter.Name)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("a", 121), "bad\nname"} {
		if _, err := store.RenameScanNode(remote.ID, bad, "test"); !errors.Is(err, ErrScanNodeNameInvalid) {
			t.Fatalf("rename %q err = %v, want ErrScanNodeNameInvalid", bad, err)
		}
	}
	if _, err := store.RenameScanNode(remote.ID, local.Name, "test"); !errors.Is(err, ErrScanNodeNameConflict) {
		t.Fatalf("rename to existing name err = %v, want ErrScanNodeNameConflict", err)
	}
	same, err := store.RenameScanNode(remote.ID, "香港-出口节点", "operator renamed node")
	if err != nil {
		t.Fatal(err)
	}
	if same.Name != "香港-出口节点" {
		t.Fatalf("idempotent rename name = %q", same.Name)
	}
}
