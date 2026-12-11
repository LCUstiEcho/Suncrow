package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPausedTasksForWorkerListsRestorableBindings(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	tag := fmt.Sprintf("worker-recovery-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`, tag, tag,
	).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	workerID, tunnelID := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE name=$1`, tag)
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
		d.Close()
	})
	for _, r := range []struct {
		id, name, mode string
	}{
		{workerID, tag + "-worker", "worker"},
		{tunnelID, tag + "-tunnel", "tunnel"},
	} {
		if _, err := d.Exec(`
INSERT INTO runners(id, name, company_id, status, desired_state, execution_mode, capabilities, capacity)
VALUES ($1,$2,$3,'online','active',$4,'["exec","egress"]'::jsonb,4)`,
			r.id, r.name, companyID, r.mode); err != nil {
			t.Fatal(err)
		}
	}
	task, err := d.CreateTaskWithOptions(tag, "recovery", TaskCreateOptions{CompanyIDs: []int64{companyID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
UPDATE tasks SET runner_id=$2, egress_runner_id=$3, egress_company_id=$4,
    execution_state='paused_runner_offline'
WHERE id=$1`, task.ID, workerID, tunnelID, companyID); err != nil {
		t.Fatal(err)
	}

	got, err := d.TaskExecution().PausedTasksForWorker(context.Background(), workerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TaskID != task.ID || got[0].TunnelID != tunnelID {
		t.Fatalf("paused tasks = %+v, want task=%d tunnel=%s", got, task.ID, tunnelID)
	}
	workers, err := d.TaskExecution().PausedWorkersForTunnel(context.Background(), tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0] != workerID {
		t.Fatalf("paused workers = %v, want [%s]", workers, workerID)
	}

	if _, err := d.Exec(`UPDATE tasks SET execution_state='assigned' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	got, err = d.TaskExecution().PausedTasksForWorker(context.Background(), workerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("assigned task still listed as paused: %+v", got)
	}

	// A failed restore revokes the new reservation but keeps the binding.
	if err := d.TaskExecution().RevokeActiveReservation(
		context.Background(), task.ID, "test", "restore failed",
	); err != nil {
		t.Fatal(err)
	}
	var state, boundWorker, boundTunnel string
	if err := d.QueryRow(`
SELECT execution_state, runner_id::text, egress_runner_id::text FROM tasks WHERE id=$1`,
		task.ID).Scan(&state, &boundWorker, &boundTunnel); err != nil {
		t.Fatal(err)
	}
	if state != "paused_runner_offline" || boundWorker != workerID || boundTunnel != tunnelID {
		t.Fatalf("after revoke state=%s worker=%s tunnel=%s", state, boundWorker, boundTunnel)
	}
}
