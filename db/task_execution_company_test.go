package db

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Tasks created through the API record company links in task_scope only; the
// legacy tasks.company_id anchor used to stay NULL, which made preflight reject
// every such task with "task has no company". Creation must mirror the first
// company, and preflight must still resolve older NULL rows from the approved
// task scope.
func TestTaskPreflightResolvesPrimaryCompanyFromScope(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	tag := fmt.Sprintf("primary-company-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`, tag, tag,
	).Scan(&companyID); err != nil {
		d.Close()
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, net, raw, approved_by_operator)
VALUES ($1, 'cidr', '192.168.204.131/32', '192.168.204.131/32', true)`, companyID); err != nil {
		d.Close()
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now() - interval '1 hour', now() + interval '1 hour')`,
		companyID, tag); err != nil {
		d.Close()
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions(tag, "primary company", TaskCreateOptions{
		CompanyIDs: []int64{companyID},
	})
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	tunnelID := uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
		d.Close()
	})

	var mirrored sql.NullInt64
	if err := d.QueryRow(`SELECT company_id FROM tasks WHERE id=$1`, task.ID).Scan(&mirrored); err != nil {
		t.Fatal(err)
	}
	if !mirrored.Valid || mirrored.Int64 != companyID {
		t.Fatalf("tasks.company_id = %+v, want %d", mirrored, companyID)
	}

	// Legacy rows have the anchor NULL; preflight must recover it.
	if _, err := d.Exec(`UPDATE tasks SET company_id=NULL WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO runners(id, name, company_id, status, desired_state, execution_mode, capabilities, capacity)
VALUES ($1, $2, $3, 'online', 'active', 'tunnel', '["proxy"]'::jsonb, 4)`,
		tunnelID, tag+"-tunnel", companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO runner_reachability(runner_id, kind, value, cidr, source, port, last_verified_at)
VALUES ($1, 'cidr', '192.168.204.131/32', '192.168.204.131/32', 'probe', 0, now())`,
		tunnelID); err != nil {
		t.Fatal(err)
	}

	result, err := d.TaskExecution().Preflight(context.Background(), task.ID, TaskPreflightRequest{
		TunnelID:             tunnelID,
		LocalWorker:          true,
		RequiredCapabilities: []string{"exec", "egress"},
		TTLSeconds:           600,
		MaxStreams:           4,
	}, "test")
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if result.Binding.CompanyID != companyID {
		t.Fatalf("binding company = %d, want %d", result.Binding.CompanyID, companyID)
	}
	if result.Binding.Reservation == nil || result.Binding.Reservation.CompanyID != companyID {
		t.Fatalf("reservation = %+v", result.Binding.Reservation)
	}
	if got := result.Binding.RequiredCapabilities; len(got) != 2 || got[0] != "exec" || got[1] != "egress" {
		t.Fatalf("binding required capabilities = %v", got)
	}
	if !scopeContainsCIDR(result.Binding.Scope, "192.168.204.131/32") {
		t.Fatalf("binding scope = %+v", result.Binding.Scope)
	}
	if err := d.QueryRow(`SELECT company_id FROM tasks WHERE id=$1`, task.ID).Scan(&mirrored); err != nil {
		t.Fatal(err)
	}
	if !mirrored.Valid || mirrored.Int64 != companyID {
		t.Fatalf("backfilled tasks.company_id = %+v, want %d", mirrored, companyID)
	}
}

func scopeContainsCIDR(scope AuthorizationScope, want string) bool {
	for _, cidr := range scope.CIDRs {
		if cidr == want {
			return true
		}
	}
	return false
}
