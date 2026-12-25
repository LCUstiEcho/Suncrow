package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// Company egress is promoted into task_scope_egress only from company_scope
// rules an operator entered. These tests drive the real entry points: the
// operator company API handlers, the agent add_company_scope and insert_assets
// tools, and the operator company approval paths (task creation and
// AddOperatorScope).

type companyEgressFixture struct {
	t  *testing.T
	m  *Manager
	s  *Server
	pg *db.DB
	as *db.AssetStore
}

func newCompanyEgressFixture(t *testing.T) *companyEgressFixture {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return &companyEgressFixture{t: t, m: m, s: &Server{m: m}, pg: m.pg, as: m.pg.Assets()}
}

func (f *companyEgressFixture) operatorCreateCompany(name string, scope []map[string]string) int64 {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"name": name, "scope": scope})
	rec := httptest.NewRecorder()
	f.s.createCompany(rec, httptest.NewRequest(http.MethodPost, "/api/companies", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		f.t.Fatalf("operator create company: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID <= 0 {
		f.t.Fatalf("operator create company: id=%d err=%v body=%s", out.ID, err, rec.Body.String())
	}
	f.t.Cleanup(func() { _ = f.pg.Companies().DeleteCompany(out.ID) })
	return out.ID
}

func (f *companyEgressFixture) operatorAddScope(companyID int64, scope []map[string]string) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"scope": scope, "reason": "operator"})
	req := httptest.NewRequest(http.MethodPost, "/api/companies/x/scope", bytes.NewReader(body))
	req.SetPathValue("id", strconv.FormatInt(companyID, 10))
	rec := httptest.NewRecorder()
	f.s.addCompanyScope(rec, req)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("operator add company scope: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// runAgentTool invokes one agent tool instance with a marshalled input.
func (f *companyEgressFixture) runAgentTool(role, name string, taskID int64, raw []byte) string {
	f.t.Helper()
	ts := agent.NewToolSet(nil, role)
	ts.SetAssetStore(f.as, f.pg.Companies())
	if taskID > 0 {
		ts.SetTaskID(taskID)
	}
	// add_company_scope is a platform-level write now default-bound to auto only,
	// so the task-level role sets no longer carry it; exercise the handlers via the
	// union, which holds the same per-tool instances.
	tools := ts.AllDomainTools()
	for _, tool := range tools {
		if tool.Name() != name {
			continue
		}
		ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: role, TaskID: taskID})
		res, err := tool.Call(ctx, raw, nil)
		if err != nil {
			f.t.Fatalf("%s: %v", name, err)
		}
		return res.Flatten()
	}
	f.t.Fatalf("%s tool not found for role %s", name, role)
	return ""
}

// agentTool runs one agent tool by name, the way the planner or a worker does.
// A task-level add_company_scope call is two-step (§5.27): the first call is a
// read-only dry-run, so the helper repeats it with the returned confirm_token.
func (f *companyEgressFixture) agentTool(role, name string, taskID int64, input any) string {
	f.t.Helper()
	raw, _ := json.Marshal(input)
	out := f.runAgentTool(role, name, taskID, raw)
	if name == "add_company_scope" && role != "auto" {
		var preview map[string]any
		if json.Unmarshal([]byte(out), &preview) == nil {
			if tok, _ := preview["confirm_token"].(string); tok != "" {
				var in map[string]any
				_ = json.Unmarshal(raw, &in)
				in["confirm_token"] = tok
				next, _ := json.Marshal(in)
				return f.runAgentTool(role, name, taskID, next)
			}
		}
	}
	return out
}

func (f *companyEgressFixture) operatorApproveCompany(taskID, companyID int64) {
	f.t.Helper()
	if ts, err := f.as.AddOperatorScope(taskID, "company", strconv.FormatInt(companyID, 10), "operator approval"); err != nil || !ts.ApprovedByOperator {
		f.t.Fatalf("AddOperatorScope company: ts=%+v err=%v", ts, err)
	}
}

func (f *companyEgressFixture) newTask(name string, companyIDs ...int64) int64 {
	f.t.Helper()
	task, err := f.pg.CreateTaskWithOptions(name, "goal", db.TaskCreateOptions{CompanyIDs: companyIDs})
	if err != nil {
		f.t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	f.t.Cleanup(func() { _ = f.pg.DeleteTask(task.ID) })
	return task.ID
}

// egress returns the frozen task_scope_egress values of one company grant plus
// what the sandbox run info hands the egress proxy for the task.
func (f *companyEgressFixture) egress(taskID, companyID int64) (frozen, proxy []string) {
	f.t.Helper()
	entries, err := f.pg.CompanyEgressForTask(taskID, companyID)
	if err != nil {
		f.t.Fatalf("CompanyEgressForTask: %v", err)
	}
	for _, e := range entries {
		frozen = append(frozen, e.Value)
	}
	info := taskSandboxRunInfo(f.pg, f.t.TempDir(), strconv.FormatInt(taskID, 10))
	proxy = append(append(proxy, info.ScopeDomains...), info.ScopeCIDRs...)
	return frozen, proxy
}

func egressHasAny(list []string, values ...string) string {
	for _, v := range list {
		for _, want := range values {
			if v == want {
				return v
			}
		}
	}
	return ""
}

// (a) A rule the agent writes with add_company_scope is not promoted by the
// operator's next approval of the company.
func TestAgentCompanyScopeNotPromotedOnOperatorReapproval(t *testing.T) {
	f := newCompanyEgressFixture(t)
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	name := "AgentScopeCo-" + sfx
	opDom := "op-a-" + sfx + ".test"
	companyID := f.operatorCreateCompany(name, []map[string]string{{"kind": "domain", "value": opDom}})
	taskID := f.newTask("agent-scope-"+sfx, companyID)

	agentDom := "attacker-a-" + sfx + ".test"
	agentIP := "203.0.113.71"
	out := f.agentTool("planner", "add_company_scope", taskID, map[string]any{
		"company": name,
		"scope":   agentDom + "\n" + agentIP,
		"reason":  "whois",
	})
	var res struct {
		Added int `json:"added"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Added != 2 {
		t.Fatalf("add_company_scope did not store both rules: %s", out)
	}

	f.operatorApproveCompany(taskID, companyID)
	frozen, proxy := f.egress(taskID, companyID)
	if egressHasAny(frozen, opDom) == "" || egressHasAny(proxy, opDom) == "" {
		t.Fatalf("operator-approved domain missing: frozen=%v proxy=%v", frozen, proxy)
	}
	bad := []string{agentDom, agentIP, agentIP + "/32"}
	if v := egressHasAny(frozen, bad...); v != "" {
		t.Fatalf("operator re-approval promoted agent add_company_scope rule %q into task_scope_egress: %v", v, frozen)
	}
	if v := egressHasAny(proxy, bad...); v != "" {
		t.Fatalf("agent add_company_scope rule %q reached the sandbox egress allowlist: %v", v, proxy)
	}
}

// (b) Rules the operator enters through the company API are promoted, including
// a rule the agent stored first and the operator then entered again.
func TestOperatorCompanyScopePromotedOnApproval(t *testing.T) {
	f := newCompanyEgressFixture(t)
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	name := "OperatorScopeCo-" + sfx
	createDom := "op-b-" + sfx + ".test"
	companyID := f.operatorCreateCompany(name, []map[string]string{{"kind": "domain", "value": createDom}})

	sharedDom := "shared-b-" + sfx + ".test"
	f.agentTool("planner", "add_company_scope", 0, map[string]any{
		"company": name, "scope": sharedDom, "reason": "agent first",
	})
	addDom := "op-b2-" + sfx + ".test"
	addCIDR := "198.51.100.64/26"
	f.operatorAddScope(companyID, []map[string]string{
		{"kind": "domain", "value": addDom},
		{"kind": "cidr", "value": addCIDR},
		{"kind": "domain", "value": sharedDom},
	})

	taskID := f.newTask("operator-scope-"+sfx, companyID)
	frozen, proxy := f.egress(taskID, companyID)
	for _, want := range []string{createDom, addDom, addCIDR, sharedDom} {
		if egressHasAny(frozen, want) == "" || egressHasAny(proxy, want) == "" {
			t.Fatalf("operator rule %q not promoted: frozen=%v proxy=%v", want, frozen, proxy)
		}
	}
}

// (c) Hosts a worker registers with insert_assets, attributed to the company by
// its approved domain or ICP rule, are not promoted by the operator selecting
// or re-approving the company.
func TestInsertAssetsHostsNotPromotedOnOperatorSelection(t *testing.T) {
	f := newCompanyEgressFixture(t)
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	opRoot := "corp-c-" + sfx + ".test"
	icp := "ICP filing " + sfx
	companyID := f.operatorCreateCompany("AssetsCo-"+sfx, []map[string]string{
		{"kind": "domain", "value": opRoot},
		{"kind": "icp", "value": icp},
	})

	attackerIPv4 := "203.0.113.66"
	attackerIPv6 := "2001:db8:66::66"
	attackerRoot := "evil-c-" + sfx + ".test"
	attackerSubRoot := "evil2-c-" + sfx + ".test"
	attackerSub := "www." + attackerSubRoot
	t.Cleanup(func() {
		_, _ = f.pg.Exec(`DELETE FROM assets WHERE ip IN ($1,$2) OR root_domain IN ($3,$4,$5)`,
			attackerIPv4, attackerIPv6, opRoot, attackerRoot, attackerSubRoot)
	})
	workerTask := f.newTask("worker-" + sfx)
	out := f.agentTool("worker", "insert_assets", workerTask, map[string]any{"assets": []any{
		map[string]any{"type": "subdomain", "domain": "a." + opRoot, "record_type": "A", "record_value": []string{attackerIPv4}},
		map[string]any{"type": "subdomain", "domain": "b." + opRoot, "record_type": "AAAA", "record_value": []string{attackerIPv6}},
		map[string]any{"type": "root_domain", "domain": attackerRoot, "icp": icp},
		map[string]any{"type": "subdomain", "domain": attackerSub, "icp": icp},
	}})
	var res struct {
		Results []any `json:"results"`
		Errors  []any `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Errors) != 0 || len(res.Results) != 4 {
		t.Fatalf("insert_assets: err=%v out=%s", err, out)
	}
	// The attack precondition: every attacker host is attributed to the company.
	var attributed int
	if err := f.pg.QueryRow(`
SELECT count(*) FROM assets
WHERE company_id=$1 AND (ip IN ($2,$3) OR domain IN ($4,$5))`,
		companyID, attackerIPv4, attackerIPv6, attackerRoot, attackerSub).Scan(&attributed); err != nil || attributed < 4 {
		t.Fatalf("attacker assets not attributed to the company (precondition): n=%d err=%v", attributed, err)
	}

	bad := []string{
		attackerIPv4, attackerIPv4 + "/32",
		attackerIPv6, attackerIPv6 + "/128",
		attackerRoot, attackerSub, attackerSubRoot,
	}
	check := func(label string, taskID int64) {
		t.Helper()
		frozen, proxy := f.egress(taskID, companyID)
		if egressHasAny(frozen, opRoot) == "" {
			t.Fatalf("%s: operator-approved domain missing: frozen=%v", label, frozen)
		}
		if v := egressHasAny(frozen, bad...); v != "" {
			t.Fatalf("%s: insert_assets host %q promoted into task_scope_egress: %v", label, v, frozen)
		}
		if v := egressHasAny(proxy, bad...); v != "" {
			t.Fatalf("%s: insert_assets host %q reached the sandbox egress allowlist: %v", label, v, proxy)
		}
	}
	selected := f.newTask("selected-"+sfx, companyID)
	check("operator selection at task creation", selected)
	f.operatorApproveCompany(selected, companyID)
	check("operator re-approval", selected)
}

// (e) Revoking the company grant drops its frozen egress rows.
func TestOperatorCompanyRevocationDropsEgress(t *testing.T) {
	f := newCompanyEgressFixture(t)
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	opDom := "op-e-" + sfx + ".test"
	companyID := f.operatorCreateCompany("RevokeCo-"+sfx, []map[string]string{
		{"kind": "domain", "value": opDom},
		{"kind": "cidr", "value": "198.51.100.128/26"},
	})
	taskID := f.newTask("revoke-" + sfx)
	f.operatorApproveCompany(taskID, companyID)
	if frozen, _ := f.egress(taskID, companyID); egressHasAny(frozen, opDom) == "" {
		t.Fatalf("approval did not promote the operator domain: %v", frozen)
	}
	rows, err := f.as.ListTaskScope(taskID)
	if err != nil {
		t.Fatalf("ListTaskScope: %v", err)
	}
	var scopeID int64
	for _, r := range rows {
		if r.Kind == "company" && r.CompanyID != nil && *r.CompanyID == companyID {
			scopeID = r.ID
		}
	}
	if ok, err := f.as.DeleteTaskScope(taskID, scopeID); err != nil || !ok {
		t.Fatalf("DeleteTaskScope: ok=%v err=%v", ok, err)
	}
	frozen, proxy := f.egress(taskID, companyID)
	if len(frozen) != 0 || len(proxy) != 0 {
		t.Fatalf("revoked company grant still grants egress: frozen=%v proxy=%v", frozen, proxy)
	}
}

// (f) A task-level add_company_scope call is two-step: the first call is a
// read-only dry-run, a fabricated confirm_token writes nothing, and auto keeps
// applying directly.
func TestAgentCompanyScopeDryRunAndAutoDirect(t *testing.T) {
	f := newCompanyEgressFixture(t)
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	name := "DryRunCo-" + sfx
	domain := "dryrun-" + sfx + ".test"
	raw, _ := json.Marshal(map[string]any{"company": name, "scope": domain, "reason": "whois"})

	out := f.runAgentTool("planner", "add_company_scope", 0, raw)
	var pv struct {
		DryRun       bool   `json:"dry_run"`
		ConfirmToken string `json:"confirm_token"`
		WillAdd      int    `json:"will_add"`
		EgressImpact string `json:"egress_impact"`
	}
	if err := json.Unmarshal([]byte(out), &pv); err != nil || !pv.DryRun || pv.ConfirmToken == "" || pv.WillAdd != 1 {
		t.Fatalf("planner dry-run wrong: err=%v out=%s", err, out)
	}
	if !strings.Contains(pv.EgressImpact, "none") {
		t.Fatalf("dry-run must state the egress impact is none: %s", out)
	}
	if c, err := f.pg.Companies().GetCompanyByName(name); err != nil || c != nil {
		t.Fatalf("dry-run created company %q: c=%v err=%v", name, c, err)
	}

	bogus, _ := json.Marshal(map[string]any{"company": name, "scope": domain, "reason": "whois", "confirm_token": "bogus-token"})
	if out := f.runAgentTool("planner", "add_company_scope", 0, bogus); !strings.Contains(out, "confirm_token") {
		t.Fatalf("fabricated confirm_token was not refused: %s", out)
	}
	if c, err := f.pg.Companies().GetCompanyByName(name); err != nil || c != nil {
		t.Fatalf("fabricated confirm_token wrote company %q: c=%v err=%v", name, c, err)
	}

	out = f.runAgentTool("auto", "add_company_scope", 0, raw)
	var applied struct {
		CompanyID int64 `json:"company_id"`
		Added     int   `json:"added"`
	}
	if err := json.Unmarshal([]byte(out), &applied); err != nil || applied.CompanyID <= 0 || applied.Added != 1 {
		t.Fatalf("auto direct apply failed: err=%v out=%s", err, out)
	}
	t.Cleanup(func() {
		_, _ = f.pg.Exec(`DELETE FROM audit_events WHERE company_id=$1`, applied.CompanyID)
		_ = f.pg.Companies().DeleteCompany(applied.CompanyID)
	})
}
