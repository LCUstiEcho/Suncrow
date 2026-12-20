package server

import (
	"context"
	"log"
	"strconv"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// recomputeGoalProofsForTask re-verifies every met goal of the task against
// the task's current evidence and reopens any goal whose proof no longer
// holds (or whose requirements were edited). It is called after evidence or
// scope mutations that can invalidate a proof.
func (s *Server) recomputeGoalProofsForTask(ctx context.Context, t *Task) {
	if t == nil || t.Store == nil {
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		return
	}
	s.recomputeGoalProofsWithStore(ctx, taskID, t.Store, func() { s.reviveTaskFromAgent(t) })
}

// recomputeGoalProofsWithStore re-verifies every met goal of taskID against
// the task's current evidence and calls revive when at least one goal was
// reopened. It works from the persisted exploration store alone so a caller
// without a loaded task handle can still reconcile persisted goal state. The
// task status revival itself belongs to the loaded-task path: Manager loads
// every persisted task at startup, so a live task normally has a handle.
func (s *Server) recomputeGoalProofsWithStore(ctx context.Context, taskID int64, store *db.ExplorationStore, revive func()) {
	if store == nil || taskID <= 0 {
		return
	}
	tsx := agent.NewToolSet(store, "system")
	tsx.SetTaskID(taskID)
	if es := s.evidenceStore(); es != nil {
		tsx.SetTaskTrafficChecker(es.TrafficExistsForTask)
		tsx.SetTaskTrafficHostChecker(es.TrafficHostForTask)
		tsx.SetTaskHostScopeChecker(es.TaskHostInApprovedScope)
	}
	out, err := tsx.RecomputeGoalProofs(ctx)
	if err != nil {
		log.Printf("[goals] task %d proof recomputation failed (goals keep their current state until the next check): %v", taskID, err)
		return
	}
	if len(out.Reopened) > 0 {
		log.Printf("[goals] task %d reopened %d met goal(s) whose proof no longer holds: %v", taskID, len(out.Reopened), out.Reopened)
		if revive != nil {
			revive()
		} else {
			log.Printf("[goals] task %d has no loaded handle; task status was not revived", taskID)
		}
	}
}

// recomputeGoalProofsForFinding resolves the finding's task and recomputes.
func (s *Server) recomputeGoalProofsForFinding(ctx context.Context, findingID int64) {
	f, err := s.m.pg.GetFinding(findingID)
	if err != nil || f == nil || f.TaskID == nil {
		return
	}
	taskID := *f.TaskID
	if t, ok := s.m.Task(strconv.FormatInt(taskID, 10)); ok && t != nil && t.Store != nil {
		s.recomputeGoalProofsForTask(ctx, t)
		return
	}
	dt, err := s.m.pg.GetTask(taskID)
	if err != nil || dt == nil {
		return
	}
	// The persisted goal state is still reconciled when the handle is not
	// loaded; task status stays untouched on this fallback path.
	s.recomputeGoalProofsWithStore(ctx, taskID, s.m.pg.Exploration(dt.ExplorationID), nil)
}
