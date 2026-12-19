package db

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestClassifyFindingSemantics(t *testing.T) {
	tests := []struct {
		name               string
		status             string
		effectiveDuplicate bool
		proofValid         bool
		openForAction      bool
		currentProgress    bool
	}{
		{name: "empty defaults to pending", openForAction: true, proofValid: true, currentProgress: true},
		{name: "pending", status: FindingPending, proofValid: true, openForAction: true, currentProgress: true},
		{name: "in progress", status: FindingInProgress, proofValid: true, openForAction: true, currentProgress: true},
		{name: "confirmed", status: FindingConfirmed, proofValid: true, openForAction: true, currentProgress: true},
		{name: "valid duplicate link", status: FindingPending, effectiveDuplicate: true, proofValid: true},
		{name: "resolved", status: FindingResolved, proofValid: true},
		{name: "fixed", status: FindingFixed, proofValid: true},
		{name: "risk accepted", status: FindingRiskAccepted, proofValid: true},
		{name: "false positive", status: FindingFalsePositive},
		{name: "ignored", status: FindingIgnored},
		{name: "explicit duplicate", status: FindingDuplicate},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ClassifyFinding(test.status, test.effectiveDuplicate)
			if got.ProofValid != test.proofValid || got.OpenForAction != test.openForAction || got.CurrentProgress != test.currentProgress {
				t.Fatalf("ClassifyFinding(%q, %v)=%+v, want proof=%v open=%v progress=%v",
					test.status, test.effectiveDuplicate, got, test.proofValid, test.openForAction, test.currentProgress)
			}
		})
	}
}

func TestAssessFindingsUsesCanonicalLifecycleAndStructuredHosts(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	task, err := d.CreateTask("finding semantics", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)

	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("finding-semantics-%d.example", suffix)
	hostA := "a." + root
	hostB := "b." + root
	assetA := seedTreeAsset(t, d, "subdomain", map[string]any{"domain": hostA, "root_domain": root})
	assetB := seedTreeAsset(t, d, "subdomain", map[string]any{"domain": hostB, "root_domain": root})
	defer d.Exec(`DELETE FROM assets WHERE root_domain=$1`, root)

	es := d.Exploration(task.ExplorationID)
	input := RecordFindingInput{
		TaskID: task.ID, ExplorationID: task.ExplorationID,
		VulnClass: "SQLi", Severity: SeverityHigh, Summary: "canonical SQL injection",
		Evidence: "GET /search?id=1", Worker: "test", AssetIDs: []int64{assetA},
	}
	canonical, err := es.RecordFinding(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := es.RecordFinding(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.DuplicateOf != canonical.FindingID {
		t.Fatalf("duplicate_of=%d, want %d", duplicate.DuplicateOf, canonical.FindingID)
	}

	nodes, err := es.ListByKind(KindFinding, 10)
	if err != nil {
		t.Fatal(err)
	}
	assess := func() map[int64]FindingAssessment {
		t.Helper()
		got, assessErr := es.AssessFindings(nodes)
		if assessErr != nil {
			t.Fatal(assessErr)
		}
		return got
	}
	got := assess()
	canonicalAssessment := got[canonical.NodeID]
	if !canonicalAssessment.Semantics.OpenForAction || len(canonicalAssessment.Hosts) != 1 || canonicalAssessment.Hosts[0] != hostA {
		t.Fatalf("canonical assessment=%+v", canonicalAssessment)
	}
	duplicateAssessment := got[duplicate.NodeID]
	if !duplicateAssessment.Semantics.ProofValid || duplicateAssessment.Semantics.OpenForAction ||
		!duplicateAssessment.EffectiveDuplicate || len(duplicateAssessment.Hosts) != 1 || duplicateAssessment.Hosts[0] != hostA {
		t.Fatalf("duplicate assessment=%+v", duplicateAssessment)
	}

	if _, err := d.Exec(`UPDATE findings SET status=$2 WHERE id=$1`, canonical.FindingID, FindingFalsePositive); err != nil {
		t.Fatal(err)
	}
	got = assess()
	duplicateAssessment = got[duplicate.NodeID]
	if duplicateAssessment.EffectiveDuplicate || !duplicateAssessment.Semantics.OpenForAction {
		t.Fatalf("invalid canonical must not suppress observation: %+v", duplicateAssessment)
	}

	if _, err := d.SetFindingStatus(canonical.FindingID, FindingFixed); err != nil {
		t.Fatal(err)
	}
	got = assess()
	canonicalAssessment = got[canonical.NodeID]
	duplicateAssessment = got[duplicate.NodeID]
	if !canonicalAssessment.Semantics.ProofValid || canonicalAssessment.Semantics.OpenForAction {
		t.Fatalf("fixed canonical assessment=%+v", canonicalAssessment)
	}
	if !duplicateAssessment.EffectiveDuplicate || duplicateAssessment.Semantics.OpenForAction {
		t.Fatalf("duplicate of proof-valid fixed canonical=%+v", duplicateAssessment)
	}

	other, err := es.RecordFinding(context.Background(), RecordFindingInput{
		TaskID: task.ID, ExplorationID: task.ExplorationID,
		VulnClass: "XSS", Severity: SeverityMedium, Summary: "host B finding",
		Evidence: "GET /profile", Worker: "test", AssetIDs: []int64{assetB},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err = es.ListByKind(KindFinding, 10)
	if err != nil {
		t.Fatal(err)
	}
	otherAssessment := assess()[other.NodeID]
	if len(otherAssessment.Hosts) != 1 || otherAssessment.Hosts[0] != hostB {
		t.Fatalf("host B assessment=%+v", otherAssessment)
	}

	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("finding-semantics-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	scopeID := scope.ID
	intranetHost := fmt.Sprintf("dc01.%d.example", suffix)
	refID := assetPlaneTestRef(t, d, scopeID, "intranet", "host", fmt.Sprintf("host-%d", suffix), intranetHost)
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_refs WHERE id=$1`, refID)
		_, _ = d.Companies().DeleteCompanyWithAssets(companyID, true)
	}()
	if _, err := d.Exec(`INSERT INTO intranet_hosts(ref_id,owner_scope_id,host_key,hostname,fqdn,ip_addresses)
VALUES($1,$2,$3,$4,$4,ARRAY['10.66.0.1'])`, refID, scopeID, fmt.Sprintf("host-%d", suffix), intranetHost); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO task_asset_refs(task_id,asset_ref_id) VALUES($1,$2)`, task.ID, refID); err != nil {
		t.Fatal(err)
	}
	intranetFinding, err := es.RecordFinding(context.Background(), RecordFindingInput{
		TaskID: task.ID, ExplorationID: task.ExplorationID,
		VulnClass: "Kerberos", Severity: SeverityHigh, Summary: "intranet host finding",
		Evidence: "host evidence", Worker: "test", AssetRefIDs: []int64{refID},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err = es.ListByKind(KindFinding, 10)
	if err != nil {
		t.Fatal(err)
	}
	intranetAssessment := assess()[intranetFinding.NodeID]
	if !slices.Contains(intranetAssessment.Hosts, intranetHost) || !slices.Contains(intranetAssessment.Hosts, "10.66.0.1") {
		t.Fatalf("intranet asset-ref hosts=%v", intranetAssessment.Hosts)
	}
}

func TestCoverageLedgerCountsOnlyOpenNonDuplicateFindings(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	task, err := d.CreateTask("coverage finding semantics", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)

	add := func(status, suffix string) int64 {
		t.Helper()
		id, addErr := d.AddFinding(task.ID, 0, "SQLi", "SQLi "+suffix, SeverityHigh,
			"summary "+suffix, "evidence "+suffix, "test", nil)
		if addErr != nil {
			t.Fatal(addErr)
		}
		if status != FindingPending {
			if _, setErr := d.SetFindingStatus(id, status); setErr != nil {
				t.Fatal(setErr)
			}
		}
		return id
	}
	canonical := add(FindingPending, "pending")
	add(FindingInProgress, "in-progress")
	add(FindingConfirmed, "confirmed")
	add(FindingResolved, "resolved")
	add(FindingFixed, "fixed")
	add(FindingRiskAccepted, "risk-accepted")
	add(FindingFalsePositive, "false-positive")
	add(FindingIgnored, "ignored")
	add(FindingDuplicate, "explicit-duplicate")
	var automaticDuplicate int64
	if err := d.QueryRow(`INSERT INTO findings(task_id,vulnclass,name,severity,summary,evidence,status,duplicate_of)
VALUES($1,'SQLi','SQLi automatic duplicate',$2,'summary automatic','evidence automatic','pending',$3)
RETURNING id`, task.ID, SeverityHigh, canonical).Scan(&automaticDuplicate); err != nil {
		t.Fatal(err)
	}
	if automaticDuplicate <= 0 {
		t.Fatal("automatic duplicate was not inserted")
	}

	ledger, err := d.Assets().CoverageLedger(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := ledger.FindingsByClass["sqli"]; got != 3 {
		t.Fatalf("FindingsByClass[sqli]=%d, want 3: %+v", got, ledger.FindingsByClass)
	}
}
