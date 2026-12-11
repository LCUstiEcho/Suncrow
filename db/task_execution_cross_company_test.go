package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestTaskPreflightSelectsTunnelAcrossAuthorizedCompanies covers the group-task
// path: tasks.company_id stays the primary company, while the egress tunnel is
// selected from any company the frozen task scope authorizes. The selected
// worker must come from the tunnel's company so the reservation passes the
// worker-link company check.
func TestTaskPreflightSelectsTunnelAcrossAuthorizedCompanies(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	tag := fmt.Sprintf("cross-company-%d", time.Now().UnixNano())
	newCompany := func(suffix string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(
			`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`,
			tag+"-"+suffix, tag+" "+suffix,
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now() - interval '1 hour', now() + interval '1 hour')`,
			id, tag+"-"+suffix); err != nil {
			t.Fatal(err)
		}
		return id
	}
	primaryID := newCompany("primary")
	subsidiaryID := newCompany("subsidiary")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE name=$1`, tag)
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id = ANY($1::bigint[])`,
			[]int64{primaryID, subsidiaryID})
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id = ANY($1::bigint[])`,
			[]int64{primaryID, subsidiaryID})
		_, _ = d.Exec(`DELETE FROM company_scope WHERE company_id = ANY($1::bigint[])`,
			[]int64{primaryID, subsidiaryID})
		_, _ = d.Exec(`DELETE FROM companies WHERE id = ANY($1::bigint[])`,
			[]int64{primaryID, subsidiaryID})
		d.Close()
	})
	if _, err := d.Exec(`
INSERT INTO company_scope(company_id, kind, net, raw, approved_by_operator)
VALUES ($1, 'cidr', '10.30.0.0/24', '10.30.0.0/24', true)`, subsidiaryID); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions(tag, "cross-company egress", TaskCreateOptions{
		CompanyIDs: []int64{primaryID, subsidiaryID},
	})
	if err != nil {
		t.Fatal(err)
	}
	primaryWorkerID := uuid.NewString()
	subsidiaryWorkerID := uuid.NewString()
	subsidiaryTunnelID := uuid.NewString()
	for _, runner := range []struct {
		id, name, mode, capabilities string
		companyID                    int64
	}{
		{primaryWorkerID, tag + "-primary-worker", "worker", `["exec","egress"]`, primaryID},
		{subsidiaryWorkerID, tag + "-subsidiary-worker", "worker", `["exec","egress"]`, subsidiaryID},
		{subsidiaryTunnelID, tag + "-subsidiary-tunnel", "tunnel", `["proxy"]`, subsidiaryID},
	} {
		if _, err := d.Exec(`
INSERT INTO runners(id, name, company_id, status, desired_state, execution_mode, capabilities, capacity)
VALUES ($1, $2, $3, 'online', 'active', $4, $5::jsonb, 4)`,
			runner.id, runner.name, runner.companyID, runner.mode, runner.capabilities); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`
INSERT INTO runner_reachability(runner_id, kind, value, cidr, source, port, last_verified_at)
VALUES ($1, 'cidr', '10.30.0.0/24', '10.30.0.0/24', 'probe', 0, now())`,
		subsidiaryTunnelID); err != nil {
		t.Fatal(err)
	}

	result, err := d.TaskExecution().Preflight(context.Background(), task.ID, TaskPreflightRequest{
		RequiredCapabilities: []string{"exec", "egress"},
		TTLSeconds:           600,
		MaxStreams:           4,
	}, "test")
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if result.Tunnel.ID != subsidiaryTunnelID || result.Tunnel.CompanyID != subsidiaryID {
		t.Fatalf("tunnel = %+v, want %s in company %d", result.Tunnel, subsidiaryTunnelID, subsidiaryID)
	}
	if result.Worker.ID != subsidiaryWorkerID || result.Worker.CompanyID != subsidiaryID {
		t.Fatalf("worker = %+v, want %s in company %d", result.Worker, subsidiaryWorkerID, subsidiaryID)
	}
	if result.Binding.CompanyID != primaryID {
		t.Fatalf("binding company = %d, want task primary company %d", result.Binding.CompanyID, primaryID)
	}
	if result.Binding.Reservation == nil || result.Binding.Reservation.CompanyID != subsidiaryID {
		t.Fatalf("reservation = %+v, want egress company %d", result.Binding.Reservation, subsidiaryID)
	}

	// An explicit worker pins tunnel selection to that worker's company; it must
	// not silently borrow another company's tunnel.
	if _, err := d.TaskExecution().Preflight(context.Background(), task.ID, TaskPreflightRequest{
		WorkerID:             primaryWorkerID,
		RequiredCapabilities: []string{"exec", "egress"},
		TTLSeconds:           600,
		MaxStreams:           4,
	}, "test"); !errors.Is(err, ErrTaskExecutionNotReady) {
		t.Fatalf("pinned primary worker preflight error = %v, want %v", err, ErrTaskExecutionNotReady)
	}

	// Explicit worker and tunnel from different companies are rejected.
	if _, err := d.TaskExecution().Preflight(context.Background(), task.ID, TaskPreflightRequest{
		WorkerID:             primaryWorkerID,
		TunnelID:             subsidiaryTunnelID,
		RequiredCapabilities: []string{"exec", "egress"},
		TTLSeconds:           600,
		MaxStreams:           4,
	}, "test"); !errors.Is(err, ErrTaskExecutionNotReady) {
		t.Fatalf("cross-company pair preflight error = %v, want %v", err, ErrTaskExecutionNotReady)
	}

	// Without fresh reachability the subsidiary tunnel must not be selected,
	// and there is no fallback to a primary-company direct path.
	if _, err := d.Exec(`DELETE FROM runner_reachability WHERE runner_id=$1`, subsidiaryTunnelID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.TaskExecution().Preflight(context.Background(), task.ID, TaskPreflightRequest{
		RequiredCapabilities: []string{"exec", "egress"},
		TTLSeconds:           600,
		MaxStreams:           4,
	}, "test"); !errors.Is(err, ErrTaskExecutionNotReady) {
		t.Fatalf("uncovered auto preflight error = %v, want %v", err, ErrTaskExecutionNotReady)
	}
}
