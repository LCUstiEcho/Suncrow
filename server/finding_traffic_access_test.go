package server

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// get_finding_traffic / bind_finding_traffic resolve the caller's task scope the
// same way every other finding tool does: a task run's own TaskID, else the
// server-owned trigger source tasks. A manual chat carries neither and fails
// closed; another task cannot read or bind; inherited evidence stays read-only.
func TestFindingTrafficAccessRequiresCallerTaskScope(t *testing.T) {
	s, f, _ := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(f.FindingID)
	if err != nil || finding == nil || finding.TaskID == nil {
		t.Fatalf("finding fixture: %v %v", finding, err)
	}
	ownerID := *finding.TaskID
	bg := context.Background()

	// Manual chat: no TaskID and no SourceTasks.
	for _, write := range []bool{false, true} {
		if err := s.agentFindingTrafficAccess(bg, f.FindingID, write); err == nil || !strings.Contains(err.Error(), "requires a task context") {
			t.Fatalf("manual chat write=%v: err=%v", write, err)
		}
	}
	if out := workflowCall(t, bg, s.toolGetFindingTraffic(), map[string]any{"finding_id": f.FindingID}, true); !strings.Contains(out, "requires a task context") {
		t.Fatalf("manual chat get_finding_traffic: %s", out)
	}

	// The owning task run, and a triggered chat carrying that source task.
	for name, ctx := range map[string]context.Context{
		"task run":           agent.WithRunInfo(bg, agent.RunInfo{TaskID: ownerID}),
		"triggered reporter": agent.WithSourceTasks(bg, []int64{ownerID}),
	} {
		for _, write := range []bool{false, true} {
			if err := s.agentFindingTrafficAccess(ctx, f.FindingID, write); err != nil {
				t.Fatalf("%s write=%v: %v", name, write, err)
			}
		}
	}

	// Another task, directly or as the trigger source, cannot read or bind it.
	foreign, err := s.m.CreateTaskWithOptions("foreign traffic", "fixture", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	foreignID, _ := strconv.ParseInt(foreign.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(foreignID) })
	for name, ctx := range map[string]context.Context{
		"foreign task":    agent.WithRunInfo(bg, agent.RunInfo{TaskID: foreignID}),
		"foreign trigger": agent.WithSourceTasks(bg, []int64{foreignID}),
	} {
		for _, write := range []bool{false, true} {
			if err := s.agentFindingTrafficAccess(ctx, f.FindingID, write); err == nil || !strings.Contains(err.Error(), "cannot read this finding") {
				t.Fatalf("%s write=%v: err=%v", name, write, err)
			}
		}
	}

	// A task that inherited the finding reads it but cannot bind evidence to it.
	child, err := s.m.CreateTaskWithOptions("inherited traffic", "fixture", db.TaskCreateOptions{SourceTaskIDs: []int64{ownerID}})
	if err != nil {
		t.Fatal(err)
	}
	childID, _ := strconv.ParseInt(child.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(childID) })
	childCtx := agent.WithRunInfo(bg, agent.RunInfo{TaskID: childID})
	if err := s.agentFindingTrafficAccess(childCtx, f.FindingID, false); err != nil {
		t.Fatalf("inherited read refused: %v", err)
	}
	if err := s.agentFindingTrafficAccess(childCtx, f.FindingID, true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("inherited write not refused: %v", err)
	}
}
