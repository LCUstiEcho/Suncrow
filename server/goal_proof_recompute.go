package server

import (
	"context"
	"log"
	"strconv"

	"github.com/LCUstiEcho/suncrow/agent"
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
	tsx := agent.NewToolSet(t.Store, "system")
	tsx.SetTaskID(taskID)
	if es := s.evidenceStore(); es != nil {
		tsx.SetTaskTrafficChecker(es.TrafficExistsForTask)
		tsx.SetTaskTrafficHostChecker(es.TrafficHostForTask)
		tsx.SetTaskHostScopeChecker(es.TaskHostInApprovedScope)
	}
	out, err := tsx.RecomputeGoalProofs(ctx)
	if err != nil {
		log.Printf("[goals] task %s proof recomputation failed (goals keep their current state until the next check): %v", t.ID, err)
		return
	}
	if len(out.Reopened) > 0 {
		log.Printf("[goals] task %s reopened %d met goal(s) whose proof no longer holds: %v", t.ID, len(out.Reopened), out.Reopened)
		s.reviveTaskFromAgent(t)
	}
}

// recomputeGoalProofsForFinding resolves the finding's task and recomputes.
func (s *Server) recomputeGoalProofsForFinding(ctx context.Context, findingID int64) {
	f, err := s.m.pg.GetFinding(findingID)
	if err != nil || f == nil || f.TaskID == nil {
		return
	}
	t, ok := s.m.Task(strconv.FormatInt(*f.TaskID, 10))
	if !ok {
		return
	}
	s.recomputeGoalProofsForTask(ctx, t)
}
