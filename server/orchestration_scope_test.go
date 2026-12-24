package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
)

func TestDelegateToTaskScopedToCallerTaskScope(t *testing.T) {
	s, f, _ := trafficEvidenceServer(t)
	pg := s.m.pg
	finding, err := pg.GetFinding(f.FindingID)
	if err != nil || finding == nil || finding.TaskID == nil {
		t.Fatalf("finding task id unavailable: %v %v", finding, err)
	}
	ownerTask := *finding.TaskID
	other, err := s.m.CreateTask("other task", "outside the reporter's source task", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherID, _ := strconv.ParseInt(other.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = pg.DeleteFindingsByTask(otherID)
		_, _ = pg.Exec(`DELETE FROM task_archives WHERE task_id=$1`, otherID)
		_ = pg.DeleteTask(otherID)
	})

	tool := s.toolGetTaskGraph()
	call := func(ctx context.Context, taskID string) (string, bool) {
		t.Helper()
		res, err := tool.Call(ctx, json.RawMessage(fmt.Sprintf(`{"task_id":%q}`, taskID)), nil)
		if err != nil {
			t.Fatal(err)
		}
		out := res.Flatten()
		return out, strings.Contains(out, "outside this run's task scope")
	}

	// A triggered reporter run may read its source task, not a neighbouring one.
	reporterCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "reporter"})
	reporterCtx = agent.WithSourceTasks(reporterCtx, []int64{ownerTask})
	if out, refused := call(reporterCtx, strconv.FormatInt(ownerTask, 10)); refused {
		t.Fatalf("reporter refused its own source task: %s", out)
	}
	if out, refused := call(reporterCtx, other.ID); !refused {
		t.Fatalf("reporter reached a task outside SourceTasks: %s", out)
	}

	// A manual reporter chat has no source task, so it has no cross-task reach.
	manualCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "reporter"})
	if out, refused := call(manualCtx, strconv.FormatInt(ownerTask, 10)); !refused {
		t.Fatalf("manual chat reached a task: %s", out)
	}

	// Auto is the platform-wide orchestrator and keeps global reach.
	autoCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "auto"})
	if out, refused := call(autoCtx, other.ID); refused {
		t.Fatalf("auto refused a task: %s", out)
	}
}
