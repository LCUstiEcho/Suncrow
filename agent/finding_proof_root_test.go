package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// A finding linked only to a root_domain asset must not become proven by
// subdomain capture through wildcard host matching. The finding-id entry point
// used by asset priority shares the same verdict as the node-id entry point.
func TestFindingProofRejectsRootDomainGeneralization(t *testing.T) {
	ctx := context.Background()
	d, task, ts, tsx := capabilityProofFixture(t, "ex-root-proof")
	assetID := seedFindingAsset(t, d, task, "https://app.proof-root.example.test/api")
	rec := seedProvenFinding(t, d, task, "ex-root-proof", "https://app.proof-root.example.test/api", []int64{assetID})

	check, err := ts.VerifyFindingProofForFinding(ctx, task.ID, rec.FindingID, tsx.taskTrafficChecker)
	if err != nil || check == nil || !check.Proven {
		t.Fatalf("exact subdomain asset with task proof traffic must be proven: check=%+v err=%v", check, err)
	}

	rootID, err := d.Assets().UpsertRootDomain(db.UpsertRootDomainReq{Domain: "proof-root.example.test", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, rootID) })
	if _, err := d.Exec(`UPDATE findings SET asset_ids=jsonb_build_array($2::bigint) WHERE id=$1`, rec.FindingID, rootID); err != nil {
		t.Fatal(err)
	}
	check, err = ts.VerifyFindingProofForFinding(ctx, task.ID, rec.FindingID, tsx.taskTrafficChecker)
	if err != nil {
		t.Fatalf("proof check: %v", err)
	}
	if check == nil || check.Proven {
		t.Fatalf("a root_domain-only finding must not be proven by subdomain traffic: %+v", check)
	}
	if !strings.Contains(check.Reason, "root_domain") {
		t.Fatalf("reason should name the root_domain limitation: %q", check.Reason)
	}

	check, err = ts.VerifyFindingProofForTask(ctx, task.ID, rec.NodeID, tsx.taskTrafficChecker)
	if err != nil || check == nil || check.Proven {
		t.Fatalf("VerifyFindingProofForTask must agree: check=%+v err=%v", check, err)
	}
}
