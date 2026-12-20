package db

import (
	"strconv"
	"strings"
	"testing"
)

func insertEgressFixture(t *testing.T, d *DB, label string) (int64, int64) {
	t.Helper()
	var companyID, explorationID, taskID int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ($1, lower($1)) RETURNING id`, label,
	).Scan(&companyID); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	if err := d.QueryRow(
		`INSERT INTO explorations(goal) VALUES ($1) RETURNING id`, label,
	).Scan(&explorationID); err != nil {
		t.Fatalf("insert exploration: %v", err)
	}
	if err := d.QueryRow(
		`INSERT INTO tasks(name, description, goal, exploration_id) VALUES ($1, $1, $1, $2) RETURNING id`,
		label, explorationID,
	).Scan(&taskID); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	return companyID, taskID
}

func egressValues(entries []ScopeEgress) map[string]bool {
	out := make(map[string]bool, len(entries))
	for _, entry := range entries {
		out[entry.Kind+"="+entry.Value] = true
	}
	return out
}

// TestTaskEgressGrants checks the gate-facing view of a task's approved
// egress: the task's own operator-approved unexpanded rows and the entries
// frozen by approved company grants, normalized as the sandbox proxy builds
// them. Unapproved and expanded rows grant nothing, and allow rules are not
// part of the set.
func TestTaskEgressGrants(t *testing.T) {
	dsn := scratchDSN(t, "egress_grants")
	d, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	var companyID, expID, taskID int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES ('Grant Corp', 'grant corp') RETURNING id`).Scan(&companyID); err != nil {
		t.Fatalf("insert company: %v", err)
	}
	if err := d.QueryRow(`INSERT INTO explorations(goal) VALUES ('grant fixture') RETURNING id`).Scan(&expID); err != nil {
		t.Fatalf("insert exploration: %v", err)
	}
	if err := d.QueryRow(`INSERT INTO tasks(name, description, goal, exploration_id) VALUES ('grants', 'grants', 'grants', $1) RETURNING id`, expID).Scan(&taskID); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	seeds := []struct {
		stmt string
		args []any
	}{
		{`INSERT INTO task_scope(task_id, kind, net, source, approved_by_operator) VALUES ($1, 'ip', '192.0.2.5/32', 'manual', true)`, []any{taskID}},
		{`INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator) VALUES ($1, 'root_domain', 'unapproved.test', 'agent', false)`, []any{taskID}},
		{`INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator, expanded) VALUES ($1, 'subdomain', 'expanded.test', 'manual', true, true)`, []any{taskID}},
		{`INSERT INTO task_scope(task_id, kind, company_id, source, approved_by_operator) VALUES ($1, 'company', $2, 'manual', true)`, []any{taskID, companyID}},
		{`INSERT INTO task_scope_egress(task_id, kind, value, company_id) VALUES ($1, 'domain', '*.Lab.test', $2), ($1, 'cidr', '198.51.100.0/24', $2)`, []any{taskID, companyID}},
	}
	for _, s := range seeds {
		if _, err := d.Exec(s.stmt, s.args...); err != nil {
			t.Fatalf("seed (%s): %v", s.stmt, err)
		}
	}
	grants, err := d.TaskEgressGrants(taskID)
	if err != nil {
		t.Fatalf("TaskEgressGrants: %v", err)
	}
	byKind := map[string]map[string]bool{}
	for _, g := range grants {
		if byKind[g.Kind] == nil {
			byKind[g.Kind] = map[string]bool{}
		}
		byKind[g.Kind][g.Value] = true
	}
	for _, want := range []string{"lab.test"} {
		if !byKind["domain"][want] {
			t.Errorf("domains %v, want %s", byKind["domain"], want)
		}
	}
	for _, bad := range []string{"unapproved.test", "expanded.test", "*.lab.test", "*.Lab.test"} {
		if byKind["domain"][bad] {
			t.Errorf("domains %v, must not hold %s", byKind["domain"], bad)
		}
	}
	// net::text may render a /32 with or without the prefix length.
	cidrOK := false
	for v := range byKind["cidr"] {
		if strings.HasPrefix(v, "192.0.2.5") {
			cidrOK = true
		}
	}
	if !cidrOK {
		t.Errorf("cidrs %v, want the approved 192.0.2.5", byKind["cidr"])
	}
	for _, want := range []string{"198.51.100.0/24"} {
		if !byKind["cidr"][want] {
			t.Errorf("cidrs %v, want %s", byKind["cidr"], want)
		}
	}
	if len(byKind["cidr"]) != 2 {
		t.Errorf("cidrs %v, want exactly the approved ip and the frozen company range", byKind["cidr"])
	}
	if got, err := d.TaskEgressGrants(0); err != nil || got != nil {
		t.Errorf("TaskEgressGrants(0) = %v, %v, want nil, nil", got, err)
	}
}

func TestCompanyEgressSnapshotReplacesWithdrawnRules(t *testing.T) {
	d, err := Open(scratchDSN(t, "egress_snapshot_replace"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	companyID, taskID := insertEgressFixture(t, d, "snapshot Replace Co")
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, approved_by_operator)
VALUES ($1, 'domain', 'withdrawn.test', 'withdrawn.test', TRUE)`, companyID); err != nil {
		t.Fatalf("seed approved inventory: %v", err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, net, raw, approved_by_operator)
VALUES ($1, 'cidr', '198.51.100.0/24', '198.51.100.0/24', TRUE)`, companyID); err != nil {
		t.Fatalf("seed approved CIDR inventory: %v", err)
	}
	companyValue := strconv.FormatInt(companyID, 10)
	assets := d.Assets()
	if _, err := assets.AddOperatorScope(taskID, "company", companyValue, "approve inventory"); err != nil {
		t.Fatalf("initial company approval: %v", err)
	}
	initial, err := d.CompanyEgressForTask(taskID, companyID)
	if err != nil {
		t.Fatalf("initial CompanyEgressForTask: %v", err)
	}
	initialSet := egressValues(initial)
	if !initialSet["domain=withdrawn.test"] || !initialSet["cidr=198.51.100.0/24"] {
		t.Fatalf("initial snapshot %v, want both approved rules", initialSet)
	}

	if _, err := d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID); err != nil {
		t.Fatalf("replace company inventory: %v", err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, approved_by_operator)
VALUES ($1, 'domain', 'replacement.test', 'replacement.test', TRUE)`, companyID); err != nil {
		t.Fatalf("insert replacement inventory: %v", err)
	}
	if _, err := assets.AddOperatorScope(taskID, "company", companyValue, "reapprove inventory"); err != nil {
		t.Fatalf("reapproval: %v", err)
	}
	replaced, err := d.CompanyEgressForTask(taskID, companyID)
	if err != nil {
		t.Fatalf("replaced CompanyEgressForTask: %v", err)
	}
	replacedSet := egressValues(replaced)
	if replacedSet["domain=withdrawn.test"] || replacedSet["cidr=198.51.100.0/24"] {
		t.Fatalf("withdrawn rules survived reapproval: %v", replacedSet)
	}
	if len(replacedSet) != 1 || !replacedSet["domain=replacement.test"] {
		t.Fatalf("replacement snapshot %v, want only replacement.test", replacedSet)
	}

	if _, err := d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID); err != nil {
		t.Fatalf("clear company inventory: %v", err)
	}
	if _, err := assets.AddOperatorScope(taskID, "company", companyValue, "approve empty inventory"); err != nil {
		t.Fatalf("empty reapproval: %v", err)
	}
	empty, err := d.CompanyEgressForTask(taskID, companyID)
	if err != nil {
		t.Fatalf("empty CompanyEgressForTask: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty inventory left old snapshot entries: %v", empty)
	}
}

func TestCompanyEgressSnapshotsAreCompanyScoped(t *testing.T) {
	d, err := Open(scratchDSN(t, "egress_company_scoped"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	companyA, taskID := insertEgressFixture(t, d, "snapshot A Co")
	var companyB int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ('snapshot B Co', 'snapshot b co') RETURNING id`,
	).Scan(&companyB); err != nil {
		t.Fatalf("insert company B: %v", err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, approved_by_operator)
VALUES ($1, 'domain', 'shared.test', 'shared.test', TRUE),
       ($1, 'domain', 'a-only.test', 'a-only.test', TRUE),
       ($2, 'domain', 'shared.test', 'shared.test', TRUE)`, companyA, companyB); err != nil {
		t.Fatalf("seed shared approved inventory: %v", err)
	}
	assets := d.Assets()
	if _, err := assets.AddOperatorScope(taskID, "company", strconv.FormatInt(companyA, 10), "approve A"); err != nil {
		t.Fatalf("approve A: %v", err)
	}
	scopeB, err := assets.AddOperatorScope(taskID, "company", strconv.FormatInt(companyB, 10), "approve B")
	if err != nil {
		t.Fatalf("approve B: %v", err)
	}
	if scopeB.ID <= 0 {
		t.Fatal("company B approval returned no scope row id")
	}
	before, err := d.TaskEgressGrants(taskID)
	if err != nil {
		t.Fatalf("TaskEgressGrants before revoke: %v", err)
	}
	beforeSet := egressValues(before)
	if !beforeSet["domain=shared.test"] || !beforeSet["domain=a-only.test"] {
		t.Fatalf("combined grants %v, want shared.test and a-only.test", beforeSet)
	}

	var scopeA int64
	if err := d.QueryRow(`
SELECT id FROM task_scope
WHERE task_id=$1 AND kind='company' AND company_id=$2`, taskID, companyA).Scan(&scopeA); err != nil {
		t.Fatalf("find company A scope: %v", err)
	}
	deleted, err := assets.DeleteTaskScope(taskID, scopeA)
	if err != nil || !deleted {
		t.Fatalf("DeleteTaskScope A = %v, %v", deleted, err)
	}
	grantsA, err := d.CompanyEgressForTask(taskID, companyA)
	if err != nil || len(grantsA) != 0 {
		t.Fatalf("revoked company A egress = %v, %v; want empty", grantsA, err)
	}
	grantsB, err := d.CompanyEgressForTask(taskID, companyB)
	if err != nil {
		t.Fatalf("CompanyEgressForTask B: %v", err)
	}
	if got := egressValues(grantsB); len(got) != 1 || !got["domain=shared.test"] {
		t.Fatalf("company B egress after revoking A = %v, want shared.test", got)
	}
	after, err := d.TaskEgressGrants(taskID)
	if err != nil {
		t.Fatalf("TaskEgressGrants after revoke: %v", err)
	}
	afterSet := egressValues(after)
	if !afterSet["domain=shared.test"] || afterSet["domain=a-only.test"] {
		t.Fatalf("effective grants after revoking A = %v, want only B's shared.test", afterSet)
	}
}

func TestCompanyScopedEgressMigration0134(t *testing.T) {
	dsn := scratchDSN(t, "egress_migration_0134")
	d, err := Open(dsn)
	if err != nil {
		t.Fatalf("initial open: %v", err)
	}
	companyID, taskID := insertEgressFixture(t, d, "migration 0134 Co")
	var otherID int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ('migration other', 'migration other') RETURNING id`,
	).Scan(&otherID); err != nil {
		d.Close()
		t.Fatalf("insert other company: %v", err)
	}
	legacy := []string{
		`DROP TABLE task_scope_egress`,
		`CREATE TABLE task_scope_egress (
		    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		    kind TEXT NOT NULL CHECK (kind IN ('domain','cidr')),
		    value TEXT NOT NULL,
		    company_id BIGINT REFERENCES companies(id) ON DELETE CASCADE,
		    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		    PRIMARY KEY (task_id, kind, value)
		)`,
		`CREATE INDEX idx_task_scope_egress_company ON task_scope_egress(company_id)`,
		`INSERT INTO task_scope_egress(task_id, kind, value, company_id) VALUES
		    ($1, 'domain', 'kept.test', $2),
		    ($1, 'cidr', '203.0.113.0/24', $3),
		    ($1, 'domain', 'orphan.test', NULL)`,
		`DELETE FROM schema_migrations WHERE version >= 134`,
	}
	for index, statement := range legacy {
		var args []any
		if index == 3 {
			args = []any{taskID, companyID, otherID}
		}
		if _, err := d.Exec(statement, args...); err != nil {
			d.Close()
			t.Fatalf("stage legacy schema (%d): %v", index, err)
		}
	}
	d.Close()

	upgraded, err := Open(dsn)
	if err != nil {
		t.Fatalf("open with migration 0134: %v", err)
	}
	defer upgraded.Close()
	kept, err := upgraded.CompanyEgressForTask(taskID, companyID)
	if err != nil || len(kept) != 1 || kept[0].Kind != "domain" || kept[0].Value != "kept.test" {
		t.Fatalf("migrated company grant = %v, %v; want only kept.test", kept, err)
	}
	other, err := upgraded.CompanyEgressForTask(taskID, otherID)
	if err != nil || len(other) != 1 || other[0].Kind != "cidr" || other[0].Value != "203.0.113.0/24" {
		t.Fatalf("migrated other grant = %v, %v; want only 203.0.113.0/24", other, err)
	}
	var companyIDs []int64
	rows, err := upgraded.Query(`SELECT DISTINCT company_id FROM task_scope_egress WHERE task_id=$1 ORDER BY company_id`, taskID)
	if err != nil {
		t.Fatalf("read migrated owners: %v", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("scan migrated owner: %v", err)
		}
		companyIDs = append(companyIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("iterate migrated owners: %v", err)
	}
	rows.Close()
	if len(companyIDs) != 2 {
		t.Fatalf("migrated owners = %v, want exactly the two company ids", companyIDs)
	}
	if _, err := upgraded.Exec(`
INSERT INTO task_scope_egress(task_id, company_id, kind, value)
VALUES ($1, $2, 'domain', 'kept.test')`, taskID, otherID); err != nil {
		t.Fatalf("company-scoped key still collides on the same value: %v", err)
	}
}

// TestScopeGrantsCoverHost pins the host matching rule the traffic owner scope
// gate uses: a domain grant covers the domain itself and its subdomains only,
// and an IP literal must fall inside a granted CIDR (or equal a single-IP grant).
func TestScopeGrantsCoverHost(t *testing.T) {
	grants := []ScopeEgress{
		{Kind: "domain", Value: "example.com"},
		{Kind: "domain", Value: "api.example.org"},
		{Kind: "cidr", Value: "10.0.0.0/24"},
		{Kind: "cidr", Value: "203.0.113.7"},
		{Kind: "cidr", Value: "2001:db8::/32"},
	}
	cases := []struct {
		host string
		want bool
	}{
		{"example.com", true},
		{"EXAMPLE.COM", true},
		{"example.com.", true},
		{"www.example.com", true},
		{"a.b.example.com", true},
		{"badexample.com", false},
		{"example.com.evil.test", false},
		{"example.org", false},
		{"api.example.org", true},
		{"10.0.0.7", true},
		{"10.0.1.7", false},
		{"203.0.113.7", true},
		{"203.0.113.8", false},
		{"2001:db8::1", true},
		{"2001:db9::1", false},
		{"", false},
		{"not a host", false},
	}
	for _, tc := range cases {
		if got := ScopeGrantsCoverHost(grants, tc.host); got != tc.want {
			t.Errorf("ScopeGrantsCoverHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
	if ScopeGrantsCoverHost(nil, "example.com") {
		t.Error("no grants must cover nothing")
	}
}
