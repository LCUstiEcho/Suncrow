package db

import (
	"fmt"
	"slices"
	"testing"
)

// TestAssessNodeHostsUsesStructuredAnchors checks that node host attribution
// comes only from recorded asset relations (anchors / asset refs), never from
// payload text, and that unknown or unanchored nodes stay unbound.
func TestAssessNodeHostsUsesStructuredAnchors(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	expID, err := d.CreateExploration("test", "node host bindings")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	es := d.Exploration(expID)

	hostA := fmt.Sprintf("node-hosts-a-%d.invalid", expID)
	hostB := fmt.Sprintf("node-hosts-b-%d.invalid", expID)
	assetA, err := d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: hostA})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, assetA)
	assetB, err := d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: hostB})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, assetB)

	anchored, err := es.AddNode(KindFact, map[string]any{"summary": "mentions " + hostB}, 0, "confirmed", "worker", []int64{assetA})
	if err != nil {
		t.Fatal(err)
	}
	unanchored, err := es.AddNode(KindFact, map[string]any{"summary": "claims " + hostB}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}

	got, err := es.AssessNodeHosts([]*Node{{ID: anchored}, {ID: unanchored}, {ID: 999999999}})
	if err != nil {
		t.Fatalf("AssessNodeHosts: %v", err)
	}
	hosts := got[anchored]
	if !slices.Contains(hosts, hostA) {
		t.Fatalf("anchored node hosts = %v, want %s", hosts, hostA)
	}
	if slices.Contains(hosts, hostB) {
		t.Fatalf("payload text leaked into structured hosts: %v", hosts)
	}
	if _, ok := got[unanchored]; ok {
		t.Fatalf("unanchored node must have no structured hosts: %v", got[unanchored])
	}
	if _, ok := got[999999999]; ok {
		t.Fatalf("unknown node got structured hosts: %v", got[999999999])
	}
}
