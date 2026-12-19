package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTaskExecutionScopeRevisionAndFailClosed(t *testing.T) {
	d, err := Open(scratchDSN(t, "task_execution_scope_apply"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	tag := fmt.Sprintf("scope-update-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`, tag, tag,
	).Scan(&companyID); err != nil {
		d.Close()
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions(tag, "scope update", TaskCreateOptions{CompanyIDs: []int64{companyID}})
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	workerID := uuid.NewString()
	tunnelID := uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
		d.Close()
	})

	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now() - interval '1 hour', now() + interval '1 hour')`,
		companyID, tag); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO task_scope(task_id, kind, net, source, approved_by_operator)
VALUES ($1, 'cidr', '10.20.0.0/16', 'manual', true)`, task.ID); err != nil {
		t.Fatal(err)
	}
	for _, runner := range []struct {
		id, name, mode, capabilities string
	}{
		{workerID, tag + "-worker", "worker", `["exec","taskfs","egress"]`},
		{tunnelID, tag + "-tunnel", "tunnel", `["proxy"]`},
	} {
		if _, err := d.Exec(`
INSERT INTO runners(id, name, company_id, status, desired_state, execution_mode, capabilities, capacity)
VALUES ($1, $2, $3, 'online', 'active', $4, $5::jsonb, 4)`,
			runner.id, runner.name, companyID, runner.mode, runner.capabilities); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`
UPDATE tasks
SET company_id=$1, runner_id=$2, egress_runner_id=$3, egress_company_id=$1,
    execution_state='assigned', scope_revision=1
WHERE id=$4`, companyID, workerID, tunnelID, task.ID); err != nil {
		t.Fatal(err)
	}
	reservationID := uuid.NewString()
	if _, err := d.Exec(`
INSERT INTO runner_egress_reservations
    (reservation_id, task_id, company_id, worker_runner_id, tunnel_runner_id,
     scope_revision, scope_snapshot, token_hash, expires_at, max_streams)
VALUES ($1, $2, $3, $4, $5, 1, '{"domains":[],"cidrs":["10.20.0.0/16"]}'::jsonb,
        repeat('a', 64), now() + interval '1 hour', 16)`,
		reservationID, task.ID, companyID, workerID, tunnelID); err != nil {
		t.Fatal(err)
	}

	store := d.TaskExecution()
	ctx := context.Background()
	scope, err := store.CurrentScope(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(scope.CIDRs) != 1 || scope.CIDRs[0] != "10.20.0.0/16" {
		t.Fatalf("current scope = %+v", scope)
	}
	update, err := store.UpdateActiveScope(ctx, task.ID, AuthorizationScope{
		Domains: []string{}, CIDRs: []string{"10.20.0.0/16", "10.30.0.0/16"},
	}, "test", "expand")
	if err != nil {
		t.Fatal(err)
	}
	if update.Revision != 2 || update.ReservationID != reservationID ||
		update.WorkerID != workerID || update.TunnelID != tunnelID ||
		update.WorkerRequestID == "" || update.TunnelRequestID == "" {
		t.Fatalf("update = %+v", update)
	}
	active, err := store.ActiveReservationForTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active.ScopeRevision != 2 || len(active.Scope.CIDRs) != 2 ||
		active.ScopeRuntimeState != "pending" {
		t.Fatalf("reservation = %+v", active)
	}
	route, err := store.ExecutionRoute(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if route.Reservation != nil {
		t.Fatalf("pending scope revision is routable: %+v", route.Reservation)
	}
	if applied, err := store.ConfirmScopeUpdateAck(ctx, update.WorkerRequestID, update.Revision); err != nil || applied {
		t.Fatalf("worker-only acknowledgment applied=%v err=%v; want pending", applied, err)
	}
	if applied, err := store.ConfirmScopeUpdateAck(ctx, update.TunnelRequestID, update.Revision); err != nil || !applied {
		t.Fatalf("both acknowledgments applied=%v err=%v; want applied", applied, err)
	}
	active, err = store.ActiveReservationForTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active.ScopeRuntimeState != "applied" {
		t.Fatalf("confirmed reservation state = %q, want applied", active.ScopeRuntimeState)
	}
	route, err = store.ExecutionRoute(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if route.Reservation == nil || route.Reservation.ScopeRevision != update.Revision {
		t.Fatalf("applied revision is not routable: %+v", route)
	}

	if err := store.FailClosedScopeUpdate(ctx, task.ID, "agent rejected revision"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := d.QueryRow(`SELECT execution_state FROM tasks WHERE id=$1`, task.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "paused_scope_update" {
		t.Fatalf("state = %q, want paused_scope_update", state)
	}
	var status string
	if err := d.QueryRow(
		`SELECT status FROM runner_egress_reservations WHERE reservation_id=$1`, reservationID,
	).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "revoked" {
		t.Fatalf("reservation status = %q, want revoked", status)
	}
}
