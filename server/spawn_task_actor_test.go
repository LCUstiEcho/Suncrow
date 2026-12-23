package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

func spawnTaskActorUser(t *testing.T, g *gateServer) *db.User {
	t.Helper()
	u, err := g.m.pg.CreateUser(db.NewUser{
		Username: fmt.Sprintf("spawn-actor-%d", time.Now().UnixNano()),
		Role:     db.UserRoleOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Registered before any task cleanup, so it runs last (LIFO): the
	// created_by_user_id FK is ON DELETE SET NULL, tasks are removed first.
	t.Cleanup(func() { _, _ = g.m.pg.Exec(`DELETE FROM users WHERE id=$1`, u.ID) })
	return u
}

// spawnTaskInitiator calls spawn_task with ctx and returns the created child's
// recorded created_by_user_id (0 = NULL).
func spawnTaskInitiator(t *testing.T, g *gateServer, ctx context.Context, extra map[string]any) int64 {
	t.Helper()
	desc := fmt.Sprintf("actor child %d", time.Now().UnixNano())
	args := map[string]any{"description": desc, "goal": gateTestGoal}
	for k, v := range extra {
		args[k] = v
	}
	in, _ := json.Marshal(args)
	res, err := g.s.toolSpawnTask().Call(ctx, in, nil)
	if err != nil || res.IsError {
		t.Fatalf("spawn_task: %s %v", res.Flatten(), err)
	}
	for _, task := range g.m.List() {
		if task.Description != desc {
			continue
		}
		g.cleanupTask(t, task.ID)
		n, _ := strconv.ParseInt(task.ID, 10, 64)
		uid, err := g.m.pg.TaskCreatedByUserID(context.Background(), n)
		if err != nil {
			t.Fatal(err)
		}
		return uid
	}
	t.Fatalf("task %q was not created (result %s)", desc, res.Flatten())
	return 0
}

// spawn_task records the authenticated chat sender as the task initiator; a
// run without an actor stays NULL, model-supplied fields cannot set it, and a
// task run keeps inheriting the calling task's initiator.
func TestSpawnTaskInitiatorFromRunActor(t *testing.T) {
	g := newGateServer(t)
	user := spawnTaskActorUser(t, g)

	// Chat run: the actor rides on the ctx (server-owned).
	if got := spawnTaskInitiator(t, g, agent.WithRunActor(context.Background(), user.ID), nil); got != user.ID {
		t.Errorf("chat actor: created_by_user_id = %d, want %d", got, user.ID)
	}

	// Triggered/system run: no actor → NULL (fail-closed).
	if got := spawnTaskInitiator(t, g, context.Background(), nil); got != 0 {
		t.Errorf("no actor: created_by_user_id = %d, want NULL/0", got)
	}

	// Model-supplied arguments cannot set or widen the initiator.
	extra := map[string]any{
		"created_by_user_id": user.ID,
		"created_by":         user.ID,
		"actor_id":           user.ID,
		"source_task_ids":    []string{},
		"company_ids":        []int64{},
	}
	if got := spawnTaskInitiator(t, g, context.Background(), extra); got != 0 {
		t.Errorf("model arguments set created_by_user_id = %d", got)
	}

	// Task run: a child spawned by a task inherits that task's initiator.
	parent, err := g.m.pg.CreateTaskWithOptions("actor parent task", "goal", db.TaskCreateOptions{CreatedByUserID: &user.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = g.m.pg.Exec(`DELETE FROM intercept_pending WHERE task_id=$1`, fmt.Sprint(parent.ID))
		_ = g.m.pg.DeleteTask(parent.ID)
	})
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: parent.ID})
	if got := spawnTaskInitiator(t, g, ctx, nil); got != user.ID {
		t.Errorf("task run child: created_by_user_id = %d, want inherited %d", got, user.ID)
	}
}

// The chat dispatch context carries the outbox actor, and a tool call made by
// the model of that turn (through the real harness and tool bindings) records
// the sender as the spawned task's initiator.
func TestChatTurnSpawnTaskRecordsActor(t *testing.T) {
	g := newGateServer(t)
	user := spawnTaskActorUser(t, g)
	conv, err := g.m.pg.CreateConversationGated("auto", "actor spawn", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.DeleteConversation(conv.ID) })
	busyKey := g.s.convBusyKey(conv.ID)

	rctx, cancel := g.s.agentChatRunContext(conv.ID, busyKey, user.ID)
	if got := agent.RunActorFrom(rctx); got != user.ID {
		t.Fatalf("agentChatRunContext actor = %d, want %d", got, user.ID)
	}
	cancel(context.Canceled)
	rctx0, cancel0 := g.s.agentChatRunContext(conv.ID, busyKey, 0)
	if got := agent.RunActorFrom(rctx0); got != 0 {
		t.Fatalf("actorless run carries actor %d", got)
	}
	cancel0(context.Canceled)

	desc := fmt.Sprintf("harness actor child %d", time.Now().UnixNano())
	in, _ := json.Marshal(map[string]any{"description": desc, "goal": gateTestGoal})
	g.s.cfgMu.Lock()
	g.s.chatAgent = agent.NewChatAgent(&toolCallProvider{tool: "spawn_task", input: string(in)}, "test-model", g.m.dir, nil, 10000)
	g.s.cfgMu.Unlock()
	// The fixture's server context is cancelled; the turn gets its own, with the
	// same server-owned actor value the outbox dispatch attaches.
	ctx, cancelTurn := context.WithCancelCause(intercept.WithConvID(context.Background(), conv.ID))
	ctx = agent.WithRunActor(ctx, user.ID)
	g.s.runConversationTurn(ctx, cancelTurn, conv, "spawn a child task", busyKey)

	for _, task := range g.m.List() {
		if task.Description != desc {
			continue
		}
		g.cleanupTask(t, task.ID)
		uid, err := g.m.pg.TaskCreatedByUserID(context.Background(), taskNumericID(task.ID))
		if err != nil {
			t.Fatal(err)
		}
		if uid != user.ID {
			t.Fatalf("harness-spawned task created_by_user_id = %d, want %d", uid, user.ID)
		}
		return
	}
	t.Fatal("the model's spawn_task call created no task")
}
