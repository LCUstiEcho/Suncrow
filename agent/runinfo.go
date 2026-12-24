package agent

import (
	"context"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/traffic"
)

// RunInfo identifies WHICH run a tool call belongs to. Tool assembly only receives
// (ctx, agentKey) — the task/exploration ids live in the caller's arguments, not the
// ctx — so anything wired at assembly time (currently the Skill ledger in
// server/assembly.go) has no way to attribute a call to a task. Each run attaches
// its own RunInfo before calling AugmentTools; the wiring closure reads it once and
// captures it, so per-run attribution stays correct without threading parameters
// through the tool layer. Same pattern as TaskClock (see taskclock.go).
//
// Zero value = attribution unknown; every consumer must treat it as optional.
type RunInfo struct {
	TaskID        int64  // task registry id; 0 for non-task runs (chat sessions)
	ExplorationID int64  // exploration id; 0 when unknown
	IntentID      int64  // worker's intent node; 0 for planner/mainagent/chat
	SessionID     string // chat conversation id; empty for task runs
	TaskMode      string // task execution mode; "" = unspecified, "triage" = finding triage only
	// AgentKey is the agents.key this run executes as ("worker", "planner",
	// "mainagent", "auto", "reporter", …). Server-owned: set by the run
	// constructors below, never by model input. Tools whose answer or reach
	// depends on who is calling (mcp_status visibility, cross-task delegation)
	// read it through RunInfoFrom.
	AgentKey string
}

// explorationID reads a store's exploration id, tolerating a nil store (planner and
// worker runs can be driven without one in tests).
func explorationID(ts *db.ExplorationStore) int64 {
	if ts == nil {
		return 0
	}
	return ts.ID()
}

type runInfoKey struct{}

type runToolSetKey struct{}

// WithRunToolSet attaches the per-task ToolSet that built the current run's
// base tools. Server-side ToolResolve reads it to instantiate domain tools a
// task role is additionally bound to in the tools table against the run's own
// task (taskID, stores, recorders) instead of the startup task-less registry.
// Server-owned: set by the planner/worker/mainagent run constructors, never
// from model input.
func WithRunToolSet(ctx context.Context, ts *ToolSet) context.Context {
	if ts == nil {
		return ctx
	}
	return context.WithValue(ctx, runToolSetKey{}, ts)
}

// RunToolSetFrom reads the per-task ToolSet WithRunToolSet attached (nil when
// the run has no task scope, e.g. Auto or manual chat).
func RunToolSetFrom(ctx context.Context) *ToolSet {
	ts, _ := ctx.Value(runToolSetKey{}).(*ToolSet)
	return ts
}

// WithRunInfo attaches run attribution to ctx.
func WithRunInfo(ctx context.Context, ri RunInfo) context.Context {
	ctx = context.WithValue(ctx, runInfoKey{}, ri)
	if ri.TaskID > 0 {
		ctx = traffic.WithReadTaskIDs(ctx, []int64{ri.TaskID})
	}
	return ctx
}

// RunInfoFrom reads the RunInfo (zero value if none attached).
func RunInfoFrom(ctx context.Context) RunInfo {
	if v, ok := ctx.Value(runInfoKey{}).(RunInfo); ok {
		return v
	}
	return RunInfo{}
}

// SourceTasksFrom reads the trigger source task ids of a chat run (nil when none
// attached). ChatAgent turns are attributed with RunInfo{SessionID} only, so a
// reporter conversation triggered by task events carries those ids here instead:
// the run start attaches them, never the model's tool arguments.
func SourceTasksFrom(ctx context.Context) []int64 {
	ids, _ := ctx.Value(sourceTasksKey{}).([]int64)
	return ids
}

// WithSourceTasks attaches the task ids whose trigger events started this chat
// run. Same server-owned pattern as RunInfo: the agent cannot set or widen it.
func WithSourceTasks(ctx context.Context, ids []int64) context.Context {
	if len(ids) == 0 {
		return ctx
	}
	ctx = context.WithValue(ctx, sourceTasksKey{}, append([]int64(nil), ids...))
	return traffic.WithReadTaskIDs(ctx, ids)
}

type sourceTasksKey struct{}

// runActorKey carries the authenticated user a chat run acts for. It is set
// only from server-owned values (the outbox job's ActorID at dispatch), never
// from model input or tool arguments, so tools like spawn_task can record the
// task initiator without trusting anything the model says.
type runActorKey struct{}

// WithRunActor attaches the authenticated sender of a chat turn. A zero or
// negative id (triggered run, retest chat, system run) leaves ctx unchanged.
func WithRunActor(ctx context.Context, actorID int64) context.Context {
	if actorID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, runActorKey{}, actorID)
}

// RunActorFrom reads the actor WithRunActor attached (0 when none), meaning the
// run has no authenticated human initiator and must stay fail-closed.
func RunActorFrom(ctx context.Context) int64 {
	id, _ := ctx.Value(runActorKey{}).(int64)
	return id
}
