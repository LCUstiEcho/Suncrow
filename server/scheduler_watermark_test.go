package server

import (
	"strconv"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// With no enabled trigger at all, step() must still advance the event watermarks:
// otherwise a trigger enabled later would replay everything that happened while
// none existed.
func TestSchedulerStepWithZeroTriggersStillAdvancesWatermark(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	pg := m.pg

	enabled, err := pg.ListEnabledTriggers()
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range enabled {
		if _, err := pg.Exec(`UPDATE agent_triggers SET enabled=false WHERE id=$1`, tr.ID); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, tr := range enabled {
			_, _ = pg.Exec(`UPDATE agent_triggers SET enabled=true WHERE id=$1`, tr.ID)
		}
	})
	if left, err := pg.ListEnabledTriggers(); err != nil || len(left) != 0 {
		t.Fatalf("fixture still has %d enabled trigger(s): %v", len(left), err)
	}

	task, err := pg.CreateTaskWithOptions("scheduler watermark", "goal", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(task.ID) })
	// Start the task-create watermark at zero so the fresh task is an event above it.
	if err := pg.SetSchedState(schedKeyLastTaskCreate, "0"); err != nil {
		t.Fatal(err)
	}

	sc := &Scheduler{pg: pg}
	sc.step()

	got, err := strconv.ParseInt(sc.mustState(schedKeyLastTaskCreate), 10, 64)
	if err != nil || got < task.ID {
		t.Fatalf("task-create watermark after zero-trigger step = %q, want >= %d", sc.mustState(schedKeyLastTaskCreate), task.ID)
	}
}
