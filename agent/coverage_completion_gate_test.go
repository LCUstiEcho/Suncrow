package agent

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCoverageCompletionBlockFailsClosedOnIncompleteFrontier(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	task, err := d.CreateTaskWithOptions("coverage gate incomplete", "g", db.TaskCreateOptions{TaskMode: db.TaskModeCoverage})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	as := d.Assets()
	store := d.Exploration(task.ExplorationID)
	ts := NewToolSet(store, "planner")
	ts.SetTaskID(task.ID)
	ts.SetAssetStore(as, as.Companies())
	ts.SetTaskMode(db.TaskModeCoverage)
	ts.SetCoverageEnabled(true)

	// Zero cells (no goal risk areas and no approved scope) must block, not pass.
	if err := ts.coverageCompletionBlock(); err == nil || !strings.Contains(err.Error(), "incomplete") ||
		!strings.Contains(err.Error(), "no goal risk areas") {
		t.Fatalf("empty coverage frontier must block completion, got %v", err)
	}

	if _, err := store.AddGoal(map[string]any{"text": "test sqli", "vulnclass": "sqli"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddOperatorScope(task.ID, "subdomain", "app.example.com", "approved"); err != nil {
		t.Fatal(err)
	}
	if err := ts.coverageCompletionBlock(); err == nil || !strings.Contains(err.Error(), "uncovered frontier cell") {
		t.Fatalf("uncovered cell must block completion, got %v", err)
	}
	frontier, err := as.CoverageFrontierState(task.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, cell := range frontier.Cells {
		if n, err := as.WaiveCoverageCell(task.ID, cell.Surface, cell.RiskArea, cell.Actor, "test waiver", "tester"); err != nil || n != 1 {
			t.Fatalf("waive %s/%s: n=%d err=%v", cell.Surface, cell.RiskArea, n, err)
		}
	}
	if err := ts.coverageCompletionBlock(); err != nil {
		t.Fatalf("explicitly waived frontier must pass the gate: %v", err)
	}

	// task_mode=coverage with the coverage feature off must not silently skip
	// the gate.
	ts.SetCoverageEnabled(false)
	if err := ts.coverageCompletionBlock(); err == nil || !strings.Contains(err.Error(), "coverage feature is disabled") {
		t.Fatalf("coverage task with coverage disabled must block completion, got %v", err)
	}

	// If the mode cannot be read while coverage is disabled, completion must not
	// fall through as if this were a goal-mode task.
	ts.SetTaskMode("")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ts.coverageCompletionBlock(); err == nil || !strings.Contains(err.Error(), "cannot determine task mode") {
		t.Fatalf("unknown task mode with coverage disabled must fail closed, got %v", err)
	}
}
