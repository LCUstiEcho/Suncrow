package db

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestNormalizeRiskAreaAliases(t *testing.T) {
	cases := map[string]string{
		"SQL injection":                     "sqli",
		" SQLi ":                            "sqli",
		"BOLA":                              "idor",
		"broken object level authorization": "idor",
		"Cross-Site Scripting":              "xss",
		"command injection":                 "command_injection",
		"remote code execution":             "rce",
		"path traversal":                    "path_traversal",
		"local file inclusion":              "lfi",
		"Server-Side Request Forgery":       "ssrf",
		"custom-class":                      "custom-class",
	}
	for in, want := range cases {
		if got := NormalizeRiskArea(in); got != want {
			t.Errorf("NormalizeRiskArea(%q)=%q, want %q", in, got, want)
		}
	}
	if NormalizeRiskArea(" \n\t ") != "" {
		t.Fatal("blank risk area must normalize to empty")
	}
}

func TestCoverageSurfaceCanonicalization(t *testing.T) {
	cases := map[string]string{
		"https://API.Example.com:8443/api/orders?x=1": "https://api.example.com:8443/api/orders?x=1",
		"GET https://api.example.com/orders":          "https://api.example.com/orders",
		"api.example.com":                             "api.example.com",
		"10.0.0.0/24":                                 "10.0.0.0/24",
		"domain:example.com":                          "domain:example.com",
		"10.0.0.5":                                    "10.0.0.5",
		"/api/orders":                                 "",
		"":                                            "",
	}
	for in, want := range cases {
		if got := normalizeFrontierSurface(in); got != want {
			t.Errorf("normalizeFrontierSurface(%q)=%q, want %q", in, got, want)
		}
	}
	if got := coverageEvidenceSurface("https://api.example.com/orders"); got != "https://api.example.com/orders" {
		t.Fatalf("URL evidence mapped to %q, want the full endpoint", got)
	}
	if got := coverageEvidenceSurface("domain:example.com"); got != "" {
		t.Fatalf("single declaration addressed collection surface as %q", got)
	}
}

func TestCoverageFrontierGoalModeNoop(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("goal mode", "g", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	if n, err := d.Assets().SeedCoverageFrontier(task.ID); err != nil || n != 0 {
		t.Fatalf("goal-mode seed = %d, err=%v; want 0", n, err)
	}
	if uncovered, _, blocked, err := d.Assets().CoverageGate(task.ID); err != nil || blocked || uncovered != 0 {
		t.Fatalf("goal-mode gate = %d, blocked=%v, err=%v", uncovered, blocked, err)
	}
}

func TestCoverageFrontierSeedSyncWaiver(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("coverage frontier", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	for _, vc := range []string{"SQL injection", "XSS"} {
		if _, err := store.AddGoal(map[string]any{"text": "test " + vc, "vulnclass": vc}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	// An unapproved auto scope row must never widen the frontier.
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator) VALUES ($1,'subdomain','auto.example.com','auto',false)`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := as.SeedCoverageFrontier(task.ID); err != nil {
		t.Fatalf("seed: %v", err)
	}
	f, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || f.Mode != TaskModeCoverage || f.Total != 2 || f.Uncovered != 2 {
		t.Fatalf("frontier = %+v, err=%v", f, err)
	}
	if uncovered, sample, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 2 || len(sample) != 2 {
		t.Fatalf("gate uncovered=%d blocked=%v sample=%d err=%v", uncovered, blocked, len(sample), err)
	}

	// An endpoint result cannot close a wider host cell.
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "https://app.example.com/api/orders", RiskArea: "SQL injection",
		Outcome: OutcomeNoIssueFound, Evidence: "fact 1", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := d.QueryRow(`SELECT state FROM coverage_frontier WHERE task_id=$1 AND surface='app.example.com' AND risk_area='sqli'`, task.ID).Scan(&state); err != nil || state != FrontierUntested {
		t.Fatalf("sqli cell state=%q err=%v after endpoint evidence, want untested", state, err)
	}
	if state != FrontierUntested {
		t.Fatalf("endpoint evidence closed wider host cell: %q", state)
	}
	if uncovered, _, blocked, _ := as.CoverageGate(task.ID); uncovered != 2 || !blocked {
		t.Fatalf("after endpoint-only coverage: uncovered=%d blocked=%v, want 2/true", uncovered, blocked)
	}
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "app.example.com", RiskArea: "SQL injection",
		Outcome: OutcomeNoIssueFound, Evidence: "host-level test", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT state FROM coverage_frontier WHERE task_id=$1 AND surface='app.example.com' AND risk_area='sqli'`, task.ID).Scan(&state); err != nil || state != FrontierVerifiedClean {
		t.Fatalf("sqli cell state=%q err=%v, want verified_clean", state, err)
	}
	if uncovered, _, blocked, _ := as.CoverageGate(task.ID); uncovered != 1 || !blocked {
		t.Fatalf("after sqli coverage: uncovered=%d blocked=%v", uncovered, blocked)
	}
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "app.example.com", RiskArea: "xss",
		Outcome: OutcomeNoIssueFound, Evidence: "fact 2", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if uncovered, _, blocked, _ := as.CoverageGate(task.ID); uncovered != 0 || blocked {
		t.Fatalf("after full coverage: uncovered=%d blocked=%v", uncovered, blocked)
	}

	// Adding an approved scope seeds new cells; a waiver requires a reason and audits.
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "admin.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	if frontier, err := as.CoverageFrontierState(task.ID, 10); err != nil || frontier.Total != 4 {
		t.Fatalf("second scope frontier = %+v, %v; want 4 cells", frontier, err)
	}
	if _, err := as.WaiveCoverageCell(task.ID, "admin.example.com", "SQL injection", "", "   ", "alice"); err == nil {
		t.Fatal("waiver without a reason must be refused")
	}
	if n, err := as.WaiveCoverageCell(task.ID, "admin.example.com", "SQL injection", "", "out of test window", "alice"); err != nil || n != 1 {
		t.Fatalf("waiver = %d, err=%v", n, err)
	}
	if uncovered, _, blocked, _ := as.CoverageGate(task.ID); uncovered != 1 || !blocked {
		t.Fatalf("after one waiver: uncovered=%d blocked=%v, want 1/true", uncovered, blocked)
	}
	var history int
	if err := d.QueryRow(`SELECT COUNT(*) FROM coverage_frontier_history WHERE task_id=$1 AND new_state='waived' AND changed_by='alice' AND reason='out of test window'`, task.ID).Scan(&history); err != nil || history != 1 {
		t.Fatalf("waiver history=%d err=%v", history, err)
	}

	// A later record_coverage must not downgrade an operator waiver.
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "admin.example.com", RiskArea: "sqli", Outcome: OutcomeNoIssueFound, Evidence: "fact 3", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT state FROM coverage_frontier WHERE task_id=$1 AND surface='admin.example.com' AND risk_area='sqli'`, task.ID).Scan(&state); err != nil || state != FrontierWaived {
		t.Fatalf("waived cell state=%q err=%v, want waived", state, err)
	}
	if strings.TrimSpace(state) == "" {
		t.Fatal("state missing")
	}
}

func TestCoverageFrontierLifecycleWithdrawsAndResets(t *testing.T) {
	d, err := Open(scratchDSN(t, "frontier_company"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("frontier lifecycle", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "SQL injection"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.SeedCoverageFrontier(task.ID); err != nil {
		t.Fatalf("initial seed: %v", err)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 1 || frontier.Uncovered != 1 {
		t.Fatalf("initial frontier = %+v, %v; want one uncovered cell", frontier, err)
	}
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "app.example.com", RiskArea: "sqli", Outcome: OutcomeNoIssueFound, Evidence: "clean", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}

	if err := as.SetTaskMode(task.ID, TaskModeGoal); err != nil {
		t.Fatalf("switch out of coverage mode: %v", err)
	}
	frontier, err = as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 0 || frontier.Uncovered != 0 || len(frontier.Cells) != 0 {
		t.Fatalf("goal-mode view leaked retired cells: %+v, %v", frontier, err)
	}
	if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || blocked || uncovered != 0 {
		t.Fatalf("goal-mode gate = %d, %v, %v; want open", uncovered, blocked, err)
	}
	var active bool
	var state string
	if err := d.QueryRow(`
SELECT active, state FROM coverage_frontier
WHERE task_id=$1 AND surface='app.example.com' AND risk_area='sqli'`, task.ID).Scan(&active, &state); err != nil {
		t.Fatal(err)
	}
	if active || state != FrontierVerifiedClean {
		t.Fatalf("retired cell active=%v state=%q; want inactive with historical state preserved", active, state)
	}
	var withdrawnHistory int
	if err := d.QueryRow(`
SELECT COUNT(*) FROM coverage_frontier_history
WHERE task_id=$1 AND new_state='withdrawn' AND changed_by='frontier_reconcile'`, task.ID).Scan(&withdrawnHistory); err != nil {
		t.Fatal(err)
	}
	if withdrawnHistory != 1 {
		t.Fatalf("withdrawal history = %d, want 1", withdrawnHistory)
	}

	if err := as.SetTaskMode(task.ID, TaskModeCoverage); err != nil {
		t.Fatalf("switch back to coverage mode: %v", err)
	}
	if err := d.QueryRow(`
SELECT active, state FROM coverage_frontier
WHERE task_id=$1 AND surface='app.example.com' AND risk_area='sqli'`, task.ID).Scan(&active, &state); err != nil {
		t.Fatal(err)
	}
	if !active || state != FrontierUntested {
		t.Fatalf("re-entered cell active=%v state=%q; want active/untested, never old clean", active, state)
	}

	scopeRows, err := as.ListTaskScope(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var scopeID int64
	for _, row := range scopeRows {
		if row.Kind == "subdomain" && row.Domain == "app.example.com" {
			scopeID = row.ID
		}
	}
	if scopeID == 0 {
		t.Fatal("approved scope row not found")
	}
	if deleted, err := as.DeleteTaskScope(task.ID, scopeID); err != nil || !deleted {
		t.Fatalf("DeleteTaskScope = %v, %v", deleted, err)
	}
	frontier, err = as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 0 {
		t.Fatalf("frontier after scope revocation = %+v, %v; want empty", frontier, err)
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved again"); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
SELECT active, state FROM coverage_frontier
WHERE task_id=$1 AND surface='app.example.com' AND risk_area='sqli'`, task.ID).Scan(&active, &state); err != nil {
		t.Fatal(err)
	}
	if !active || state != FrontierUntested {
		t.Fatalf("scope re-entry active=%v state=%q; want active/untested", active, state)
	}
}

func TestCoverageFrontierGoalChangesReconcileImmediately(t *testing.T) {
	d, err := Open(scratchDSN(t, "frontier_quota"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("frontier goals", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "api.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	goalID, err := store.AddGoal(map[string]any{"text": "test xss", "vulnclass": "XSS"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "api.example.com", RiskArea: "xss", Outcome: OutcomeNoIssueFound, Evidence: "clean", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateGoalPayload(goalID, "test sqli", "SQL injection"); err != nil {
		t.Fatalf("UpdateGoalPayload: %v", err)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 1 || frontier.Uncovered != 1 || len(frontier.Cells) != 1 {
		t.Fatalf("frontier after risk change = %+v, %v; want one uncovered sqli cell", frontier, err)
	}
	if frontier.Cells[0].RiskArea != "sqli" || frontier.Cells[0].State != FrontierUntested {
		t.Fatalf("current cell = %+v, want uncovered sqli", frontier.Cells[0])
	}
	if err := store.DeleteGoal(goalID); err != nil {
		t.Fatalf("DeleteGoal: %v", err)
	}
	frontier, err = as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 0 || frontier.Uncovered != 0 {
		t.Fatalf("frontier after deleting risk goal = %+v, %v; want empty", frontier, err)
	}
}

func TestCoverageFrontierCompanyReapprovalReconcilesSurfaces(t *testing.T) {
	d, err := Open(scratchDSN(t, "frontier_company"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("frontier company", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ('Frontier Co', 'frontier co') RETURNING id`).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, approved_by_operator)
VALUES ($1, 'domain', 'old.example.com', 'old.example.com', TRUE)`, companyID); err != nil {
		t.Fatal(err)
	}
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "SQL injection"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "company", strconv.FormatInt(companyID, 10), "approve company"); err != nil {
		t.Fatal(err)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 1 || frontier.Cells[0].Surface != "domain:old.example.com" {
		t.Fatalf("initial company frontier = %+v, %v", frontier, err)
	}
	if _, err := d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, approved_by_operator)
VALUES ($1, 'domain', 'new.example.com', 'new.example.com', TRUE)`, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "company", strconv.FormatInt(companyID, 10), "reapprove company"); err != nil {
		t.Fatal(err)
	}
	frontier, err = as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 1 || frontier.Cells[0].Surface != "domain:new.example.com" {
		t.Fatalf("reapproved company frontier = %+v, %v; want only new.example.com", frontier, err)
	}
	var oldActive bool
	if err := d.QueryRow(`
SELECT active FROM coverage_frontier
WHERE task_id=$1 AND surface='domain:old.example.com' AND risk_area='sqli'`, task.ID).Scan(&oldActive); err != nil {
		t.Fatal(err)
	}
	if oldActive {
		t.Fatal("old company surface stayed active after snapshot replacement")
	}
}

func TestRetiredCoverageCellsDoNotOccupyQuota(t *testing.T) {
	d, err := Open(scratchDSN(t, "frontier_quota"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTaskWithOptions("frontier quota", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "sqli"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "current.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO coverage_frontier(task_id, surface, risk_area, actor, state, active)
SELECT $1, 'stale-' || stamp, 'old-risk', '*', 'verified_clean', true
FROM generate_series(1, $2) AS stamp`, task.ID, MaxFrontierCells); err != nil {
		t.Fatalf("seed full stale frontier: %v", err)
	}
	if _, err := as.SeedCoverageFrontier(task.ID); err != nil {
		t.Fatalf("reconcile with full stale frontier: %v", err)
	}
	var active, inactive int
	if err := d.QueryRow(`
SELECT COUNT(*) FILTER (WHERE active), COUNT(*) FILTER (WHERE NOT active)
FROM coverage_frontier WHERE task_id=$1`, task.ID).Scan(&active, &inactive); err != nil {
		t.Fatal(err)
	}
	if active != 1 || inactive != MaxFrontierCells {
		t.Fatalf("active=%d inactive=%d; want 1/%d", active, inactive, MaxFrontierCells)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 1 || frontier.Uncovered != 1 ||
		len(frontier.Cells) != 1 || frontier.Cells[0].Surface != "current.example.com" {
		t.Fatalf("current frontier after stale retirement = %+v, %v", frontier, err)
	}
}

func TestCoverageFrontierPreservesCidrAndCollectionScope(t *testing.T) {
	d, err := Open(scratchDSN(t, "frontier_surface_kinds"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("frontier surface kinds", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	as, store := d.Assets(), d.Exploration(task.ExplorationID)
	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "SQL injection"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "cidr", "10.0.0.0/24", "approved network"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "root_domain", "example.com", "approved root collection"); err != nil {
		t.Fatal(err)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil || frontier.Total != 2 {
		t.Fatalf("initial kinded frontier = %+v, %v; want two cells", frontier, err)
	}
	surfaces := map[string]bool{}
	for _, cell := range frontier.Cells {
		surfaces[cell.Surface] = true
	}
	if !surfaces["10.0.0.0/24"] || !surfaces["domain:example.com"] {
		t.Fatalf("frontier surfaces = %v; want preserved CIDR and typed root collection", surfaces)
	}

	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "https://app.example.com/orders", RiskArea: "sqli",
		Outcome: OutcomeNoIssueFound, Evidence: "one endpoint only", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 2 {
		t.Fatalf("endpoint-only gate = %d, %v, %v; want both cells uncovered", uncovered, blocked, err)
	}

	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "10.0.0.9/24", RiskArea: "sqli",
		Outcome: OutcomeNoIssueFound, Evidence: "host bits normalize to the same network", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	var cidrState, rootState string
	if err := d.QueryRow(`
SELECT state FROM coverage_frontier
WHERE task_id=$1 AND surface='10.0.0.0/24' AND risk_area='sqli'`, task.ID).Scan(&cidrState); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`
SELECT state FROM coverage_frontier
WHERE task_id=$1 AND surface='domain:example.com' AND risk_area='sqli'`, task.ID).Scan(&rootState); err != nil {
		t.Fatal(err)
	}
	if cidrState != FrontierVerifiedClean || rootState != FrontierUntested {
		t.Fatalf("states after CIDR evidence = cidr %q root %q; want clean/untested", cidrState, rootState)
	}
	if err := as.RecordCoverage(task.ID, CoverageEntry{
		Surface: "example.com", RiskArea: "sqli",
		Outcome: OutcomeNoIssueFound, Evidence: "literal host does not prove the domain collection", ConfirmedState: FrontierVerifiedClean,
	}); err != nil {
		t.Fatal(err)
	}
	if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 1 {
		t.Fatalf("root collection gate = %d, %v, %v; want one unresolved collection cell", uncovered, blocked, err)
	}
	if n, err := as.WaiveCoverageCell(task.ID, "domain:example.com", "sqli", "", "operator accepts collection residual", "alice"); err != nil || n != 1 {
		t.Fatalf("collection waiver = %d, %v; want one", n, err)
	}
	if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || blocked || uncovered != 0 {
		t.Fatalf("gate after CIDR evidence and collection waiver = %d, %v, %v", uncovered, blocked, err)
	}
}

func TestCoverageGateFailsClosedOnIncompleteOrTruncatedFrontier(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	as := d.Assets()

	t.Run("missing risk areas and scope", func(t *testing.T) {
		task, err := d.CreateTaskWithOptions("coverage incomplete", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
		store := d.Exploration(task.ExplorationID)

		gate, err := as.CoverageGateState(task.ID)
		if err != nil || !gate.Blocked || gate.Uncovered != 0 ||
			!strings.Contains(gate.Reason, "no goal risk areas") || !strings.Contains(gate.Reason, "scope surfaces") {
			t.Fatalf("empty coverage frontier gate = %+v, err=%v; want blocked with both reasons", gate, err)
		}
		frontier, err := as.CoverageFrontierState(task.ID, 10)
		if err != nil || !frontier.Incomplete || frontier.Total != 0 || frontier.DesiredTotal != 0 ||
			!strings.Contains(frontier.IncompleteReason, "no goal risk areas") {
			t.Fatalf("empty coverage frontier = %+v, err=%v", frontier, err)
		}
		if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 0 {
			t.Fatalf("legacy gate on empty coverage task = uncovered %d blocked %v err %v", uncovered, blocked, err)
		}

		if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "sqli"}, "test"); err != nil {
			t.Fatal(err)
		}
		frontier, err = as.CoverageFrontierState(task.ID, 10)
		if err != nil || !frontier.Incomplete || !strings.Contains(frontier.IncompleteReason, "scope surfaces") ||
			strings.Contains(frontier.IncompleteReason, "risk areas") {
			t.Fatalf("goal without scope frontier = %+v, err=%v", frontier, err)
		}

		if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved"); err != nil {
			t.Fatal(err)
		}
		frontier, err = as.CoverageFrontierState(task.ID, 10)
		if err != nil || frontier.Incomplete || frontier.Truncated || frontier.Total != 1 || frontier.DesiredTotal != 1 {
			t.Fatalf("configured coverage frontier = %+v, err=%v", frontier, err)
		}
		gate, err = as.CoverageGateState(task.ID)
		if err != nil || !gate.Blocked || gate.Uncovered != 1 || gate.Reason != "" {
			t.Fatalf("configured coverage gate = %+v, err=%v; want one uncovered cell", gate, err)
		}
	})

	t.Run("risk area cap blocks even after all seeded cells are waived", func(t *testing.T) {
		task, err := d.CreateTaskWithOptions("coverage risk cap", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
		store := d.Exploration(task.ExplorationID)
		for i := 0; i < MaxFrontierRiskAreas+1; i++ {
			if _, err := store.AddGoal(map[string]any{
				"text": fmt.Sprintf("risk class %d", i), "vulnclass": fmt.Sprintf("riskclass%02d", i),
			}, "test"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved"); err != nil {
			t.Fatal(err)
		}
		frontier, err := as.CoverageFrontierState(task.ID, 200)
		if err != nil || !frontier.Truncated || !frontier.Incomplete ||
			frontier.DesiredTotal != MaxFrontierRiskAreas+1 || frontier.Total != MaxFrontierRiskAreas ||
			!strings.Contains(frontier.IncompleteReason, "risk areas exceed") {
			t.Fatalf("risk-capped frontier = %+v, err=%v", frontier, err)
		}
		if len(frontier.Cells) != MaxFrontierRiskAreas {
			t.Fatalf("risk-capped cells = %d, want %d", len(frontier.Cells), MaxFrontierRiskAreas)
		}
		for _, cell := range frontier.Cells {
			if n, err := as.WaiveCoverageCell(task.ID, cell.Surface, cell.RiskArea, cell.Actor, "test waiver", "tester"); err != nil || n != 1 {
				t.Fatalf("waive %s/%s: n=%d err=%v", cell.Surface, cell.RiskArea, n, err)
			}
		}
		gate, err := as.CoverageGateState(task.ID)
		if err != nil || !gate.Blocked || gate.Uncovered != 0 || !strings.Contains(gate.Reason, "risk areas exceed") {
			t.Fatalf("truncated frontier gate = %+v, err=%v; want blocked with zero uncovered", gate, err)
		}
		if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 0 {
			t.Fatalf("legacy gate on truncated frontier = uncovered %d blocked %v err %v", uncovered, blocked, err)
		}
	})

	t.Run("cell cap is surfaced", func(t *testing.T) {
		task, err := d.CreateTaskWithOptions("coverage cell cap", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
		store := d.Exploration(task.ExplorationID)
		for i := 0; i < MaxFrontierRiskAreas; i++ {
			if _, err := store.AddGoal(map[string]any{
				"text": fmt.Sprintf("risk class %d", i), "vulnclass": fmt.Sprintf("riskclass%02d", i),
			}, "test"); err != nil {
				t.Fatal(err)
			}
		}
		const surfaces = 64
		for i := 0; i < surfaces; i++ {
			if _, err := as.AddOperatorScope(task.ID, "subdomain", fmt.Sprintf("s%02d.example.com", i), "approved"); err != nil {
				t.Fatal(err)
			}
		}
		frontier, err := as.CoverageFrontierState(task.ID, 10)
		if err != nil || !frontier.Truncated || !frontier.Incomplete ||
			frontier.DesiredTotal != MaxFrontierRiskAreas*surfaces || frontier.DesiredTotal <= MaxFrontierCells ||
			frontier.Total != MaxFrontierCells || !strings.Contains(frontier.IncompleteReason, "exceed the limit") {
			t.Fatalf("cell-capped frontier = %+v, err=%v", frontier, err)
		}
		gate, err := as.CoverageGateState(task.ID)
		if err != nil || !gate.Blocked || gate.Uncovered == 0 || !strings.Contains(gate.Reason, "exceed the limit") {
			t.Fatalf("cell-capped gate = %+v, err=%v", gate, err)
		}
	})
}

func TestCoverageDeclaredOutcomeAloneDoesNotAdvanceFrontier(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	as := d.Assets()
	task, err := d.CreateTaskWithOptions("coverage claim boundary", "g", TaskCreateOptions{TaskMode: TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })
	store := d.Exploration(task.ExplorationID)
	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "sqli"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "claim.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []string{
		OutcomeReported, OutcomeNoIssueFound, OutcomeRuledOut,
		OutcomeNotApplicable, OutcomeNeedsFollowUp,
	} {
		if err := as.RecordCoverage(task.ID, CoverageEntry{
			Surface: "claim.example.com", RiskArea: "sqli", Outcome: outcome,
			Evidence: "worker supplied free text", Reason: "worker supplied reason",
		}); err != nil {
			t.Fatalf("record %s claim: %v", outcome, err)
		}
		var state string
		if err := d.QueryRow(`SELECT state FROM coverage_frontier
WHERE task_id=$1 AND surface='claim.example.com' AND risk_area='sqli' AND active=true`, task.ID).Scan(&state); err != nil {
			t.Fatalf("read frontier after %s: %v", outcome, err)
		}
		if state != FrontierUntested {
			t.Fatalf("claim-only outcome %s advanced frontier to %q", outcome, state)
		}
	}
	var changed int
	if err := d.QueryRow(`SELECT COUNT(*) FROM coverage_frontier_history
WHERE task_id=$1 AND new_state IN ('verified_clean','vulnerable','out_of_scope')`, task.ID).Scan(&changed); err != nil {
		t.Fatal(err)
	}
	if changed != 0 {
		t.Fatalf("claim-only writes created %d authoritative frontier transitions", changed)
	}
	if uncovered, _, blocked, err := as.CoverageGate(task.ID); err != nil || !blocked || uncovered != 1 {
		t.Fatalf("claim-only gate = uncovered %d blocked %v err %v, want 1/true", uncovered, blocked, err)
	}
}
