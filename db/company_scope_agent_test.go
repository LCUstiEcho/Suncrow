package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPreviewScopeWriteIsReadOnly checks that the dry-run impact report counts
// what a write would actually add/skip/invalid and changes nothing in the DB.
func TestPreviewScopeWriteIsReadOnly(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_scope_preview"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	cs := d.Companies()
	sfx := time.Now().UnixNano()
	name := fmt.Sprintf("Preview Co %d", sfx)
	existingDomain := fmt.Sprintf("existing-%d.test", sfx)
	companyID, _, err := cs.UpsertCompany(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM audit_events WHERE company_id=$1`, companyID)
		_ = cs.DeleteCompany(companyID)
	})
	if _, _, _, _, err := cs.AddScopeInputsChecked(companyID, []ScopeInput{{Kind: "domain", Value: existingDomain}}, "operator", true); err != nil {
		t.Fatal(err)
	}

	newDomain := fmt.Sprintf("new-%d.test", sfx)
	dupDomain := fmt.Sprintf("dup-%d.test", sfx)
	pv, err := cs.PreviewScopeWrite(name, "", []ScopeInput{
		{Kind: "domain", Value: existingDomain}, // already stored -> skip
		{Kind: "domain", Value: newDomain},      // new -> add
		{Kind: "domain", Value: dupDomain},      // new -> add
		{Kind: "domain", Value: dupDomain},      // duplicate inside the batch -> skip
		{Kind: "ip", Value: "not-an-ip"},        // invalid
	})
	if err != nil {
		t.Fatal(err)
	}
	if !pv.CompanyExists || pv.CompanyID != companyID || pv.CompanyWillBeCreated {
		t.Fatalf("company flags wrong: %+v", pv)
	}
	if pv.WillAdd != 2 || pv.WillSkip != 2 || pv.Invalid != 1 {
		t.Fatalf("impact counts add=%d skip=%d invalid=%d, want 2/2/1", pv.WillAdd, pv.WillSkip, pv.Invalid)
	}
	if pv.ExistingRules != 1 {
		t.Fatalf("existing rules = %d, want 1", pv.ExistingRules)
	}
	if len(pv.ValidationErrors) != 1 || !strings.Contains(pv.ValidationErrors[0], "not-an-ip") {
		t.Fatalf("validation errors = %v, want the invalid IP named", pv.ValidationErrors)
	}
	if pv.Digest == "" {
		t.Fatal("preview digest is empty")
	}
	var stored int
	if err := d.QueryRow(`SELECT count(*) FROM company_scope WHERE company_id=$1`, companyID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("dry-run wrote scope rows: count=%d, want 1", stored)
	}

	// A company that does not exist yet is reported as create; its rules are
	// all new and its digest differs from the existing company's preview.
	freshName := fmt.Sprintf("Fresh Co %d", sfx)
	fresh, err := cs.PreviewScopeWrite(freshName, "", []ScopeInput{{Kind: "domain", Value: newDomain}})
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.CompanyWillBeCreated || fresh.CompanyExists || fresh.WillAdd != 1 || fresh.WillSkip != 0 {
		t.Fatalf("fresh company preview wrong: %+v", fresh)
	}
	if fresh.Digest == pv.Digest {
		t.Fatal("fresh preview digest must differ from the existing company preview")
	}
}

// TestApplyAgentScopeProposalStoresUnapprovedAndAudits checks that an applied
// proposal writes the rules with approved_by_operator=false, records one audit
// row, and never touches task_scope_egress.
func TestApplyAgentScopeProposalStoresUnapprovedAndAudits(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_scope_apply"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	cs := d.Companies()
	sfx := time.Now().UnixNano()
	name := fmt.Sprintf("Apply Co %d", sfx)
	domain := fmt.Sprintf("apply-%d.test", sfx)
	var taskID int64
	task, err := d.CreateTaskWithOptions(fmt.Sprintf("scope-audit-%d", sfx), "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	taskID = task.ID
	t.Cleanup(func() { _ = d.DeleteTask(taskID) })

	res, err := cs.ApplyAgentScopeProposal(name, "", []ScopeInput{{Kind: "domain", Value: domain}}, "whois evidence", CompanyScopeWriteAudit{
		ActorType: "agent", ActorID: "planner", TaskID: taskID, ConversationID: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.CompanyCreated || res.Added != 1 || res.Skipped != 0 || res.Invalid != 0 {
		t.Fatalf("apply result = %+v", res)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM audit_events WHERE company_id=$1`, res.CompanyID)
		_ = cs.DeleteCompany(res.CompanyID)
	})
	var approved bool
	if err := d.QueryRow(`SELECT approved_by_operator FROM company_scope WHERE company_id=$1 AND domain=$2`, res.CompanyID, domain).Scan(&approved); err != nil {
		t.Fatalf("read stored rule: %v", err)
	}
	if approved {
		t.Fatal("agent-applied rule must be stored with approved_by_operator=false")
	}
	var egressRows int
	if err := d.QueryRow(`SELECT count(*) FROM task_scope_egress WHERE value=$1 OR value=$2`, domain, domain+"/32").Scan(&egressRows); err != nil {
		t.Fatal(err)
	}
	if egressRows != 0 {
		t.Fatalf("agent scope write reached task_scope_egress: %d rows", egressRows)
	}
	var actorType, actorID, action string
	var auditTaskID *int64
	var after string
	if err := d.QueryRow(`SELECT actor_type, actor_id, task_id, action, after::text
FROM audit_events WHERE company_id=$1 AND action='company.scope.agent_write' ORDER BY id DESC LIMIT 1`, res.CompanyID).
		Scan(&actorType, &actorID, &auditTaskID, &action, &after); err != nil {
		t.Fatalf("audit row missing: %v", err)
	}
	if actorType != "agent" || actorID != "planner" || auditTaskID == nil || *auditTaskID != taskID {
		t.Fatalf("audit actor wrong: type=%s id=%s task=%v", actorType, actorID, auditTaskID)
	}
	if !strings.Contains(after, `"approved_by_operator": false`) || !strings.Contains(after, `"added": 1`) {
		t.Fatalf("audit after payload = %s", after)
	}
}

// TestApplyAgentScopeProposalIsAtomicWithAudit: when the audit row cannot be
// written (here: a task id that does not exist), nothing is committed.
func TestApplyAgentScopeProposalIsAtomicWithAudit(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_scope_atomic"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	cs := d.Companies()
	sfx := time.Now().UnixNano()
	name := fmt.Sprintf("Atomic Co %d", sfx)
	domain := fmt.Sprintf("atomic-%d.test", sfx)
	if _, err := cs.ApplyAgentScopeProposal(name, "", []ScopeInput{{Kind: "domain", Value: domain}}, "why", CompanyScopeWriteAudit{
		ActorType: "agent", ActorID: "planner", TaskID: 9223372036854775807,
	}); err == nil {
		t.Fatal("expected the audit FK to fail the transaction")
	}
	var companies int
	if err := d.QueryRow(`SELECT count(*) FROM companies WHERE nkey=$1`, companyNKey(name)).Scan(&companies); err != nil {
		t.Fatal(err)
	}
	if companies != 0 {
		t.Fatal("company was committed although the audit row failed")
	}
}
