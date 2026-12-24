package server

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// bindToolToAgent adds agentKey to a seeded tool row and restores the row at
// test end.
func bindToolToAgent(t *testing.T, pg *db.DB, key, agentKey string) {
	t.Helper()
	row, err := pg.GetTool(key)
	if err != nil || row == nil {
		t.Fatalf("tool %s not seeded: %v", key, err)
	}
	origDesc, origSchema, origAgents := row.Description, row.Schema, append([]string(nil), row.Agents...)
	t.Cleanup(func() { _ = pg.UpsertToolForce(key, origDesc, origSchema, mustJSON(origAgents)) })
	agents := append(append([]string(nil), origAgents...), agentKey)
	if err := pg.UpdateTool(key, origDesc, origSchema, mustJSON(agents), true); err != nil {
		t.Fatalf("bind %s to %s: %v", key, agentKey, err)
	}
}

func callToolText(t *testing.T, tool actool.CoreTool, in string) string {
	t.Helper()
	res, err := tool.Call(context.Background(), json.RawMessage(in), &actool.ToolContext{})
	if err != nil {
		t.Fatalf("call %s: %v", tool.Name(), err)
	}
	return res.Flatten()
}

// TestToolResolveTaskRunUsesPerTaskToolSet pins §5.26: a task run that is
// additionally bound a domain tool in the tools table gets the tool from its
// own per-task ToolSet (current taskID/stores), not the startup task-less
// registry; task-less runs keep the registry; a task run without its ToolSet
// gets no task-less fallback.
func TestToolResolveTaskRunUsesPerTaskToolSet(t *testing.T) {
	pg := openToolsPG(t)
	t.Setenv("AGENT_CORE_DISABLE_INTERACTIVE_SHELL", "1")
	t.Cleanup(func() { agent.SetToolResolve(nil) })

	taskA, err := pg.CreateTaskWithOptions("tool resolve task scope A", "goal A", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(taskA.ID) })
	taskB, err := pg.CreateTaskWithOptions("tool resolve task scope B", "goal B", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(taskB.ID) })

	// Task-less registry sentinels for the same keys: if ToolResolve picked one
	// of these for a task run, calling it would return the TASK-LESS text.
	probeKeys := []string{"add_task_scope", "set_goals", "list_assets"}
	reg := map[string]actool.CoreTool{}
	for _, key := range probeKeys {
		name := key
		reg[name] = roTool(name, "task-less registry sentinel for "+name, objSchema(map[string]any{}),
			func(context.Context, json.RawMessage) (actool.Result, error) {
				return actool.Text("TASK-LESS " + name), nil
			})
	}
	wireTools(pg, reg)
	for _, key := range probeKeys {
		bindToolToAgent(t, pg, key, "worker")
	}

	as := pg.Assets()
	storeA := pg.Exploration(taskA.ExplorationID)
	storeB := pg.Exploration(taskB.ExplorationID)
	tsx := agent.NewToolSet(storeA, "worker")
	tsx.SetTaskID(taskA.ID)
	tsx.SetTaskMode(db.TaskModeGoal)
	tsx.SetAssetStore(as, as.Companies())

	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{
		TaskID: taskA.ID, ExplorationID: taskA.ExplorationID, TaskMode: db.TaskModeGoal, AgentKey: "worker",
	})
	ctx = agent.WithRunToolSet(ctx, tsx)
	resolved := names(agent.ToolResolve()(ctx, "worker", nil))

	for _, key := range probeKeys {
		tool, ok := resolved[key]
		if !ok {
			t.Fatalf("task run with extra worker binding %s did not receive the tool", key)
		}
		if text := callToolText(t, tool, `{}`); strings.Contains(text, "TASK-LESS") {
			t.Fatalf("task run resolved %s from the task-less registry: %q", key, text)
		}
	}

	// add_task_scope acts on task A (used to fail with "no current task").
	if text := callToolText(t, resolved["add_task_scope"],
		`{"kind":"subdomain","value":"scope-probe.example.com","reason":"per-task resolve test"}`); strings.Contains(text, "requires a task context") {
		t.Fatalf("add_task_scope still task-less: %q", text)
	}
	scopes, err := as.ListTaskScope(taskA.ID)
	if err != nil {
		t.Fatalf("list task A scope: %v", err)
	}
	foundScope := false
	for _, sc := range scopes {
		if sc.Domain == "scope-probe.example.com" {
			foundScope = true
		}
	}
	if !foundScope {
		t.Fatalf("add_task_scope did not write task A scope: %+v", scopes)
	}

	// set_goals ignores a foreign task_id argument and writes the current task.
	callToolText(t, resolved["set_goals"], `{"text":"per-task resolve goal","task_id":"`+strconv.FormatInt(taskB.ID, 10)+`"}`)
	goalTexts := func(store *db.ExplorationStore) string {
		nodes, err := store.ListByKind("goal", 20)
		if err != nil {
			t.Fatalf("list goals: %v", err)
		}
		var b strings.Builder
		for _, n := range nodes {
			b.Write(n.Payload)
			b.WriteByte('\n')
		}
		return b.String()
	}
	if !strings.Contains(goalTexts(storeA), "per-task resolve goal") {
		t.Fatalf("set_goals did not write task A: %s", goalTexts(storeA))
	}
	if strings.Contains(goalTexts(storeB), "per-task resolve goal") {
		t.Fatalf("set_goals wrote the foreign task_id target task B: %s", goalTexts(storeB))
	}

	// Task-less runs (Auto, manual chat, custom agents) keep using the registry.
	regResolved := names(agent.ToolResolve()(context.Background(), "worker", nil))
	tool, ok := regResolved["add_task_scope"]
	if !ok {
		t.Fatal("task-less run lost registry-injected add_task_scope")
	}
	if text := callToolText(t, tool, `{}`); !strings.Contains(text, "TASK-LESS add_task_scope") {
		t.Fatalf("task-less run did not resolve from the registry: %q", text)
	}

	// A task run without its per-task ToolSet gets no task-less fallback.
	noTS := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: taskA.ID, TaskMode: db.TaskModeGoal, AgentKey: "worker"})
	without := names(agent.ToolResolve()(noTS, "worker", nil))
	for _, key := range probeKeys {
		if _, ok := without[key]; ok {
			t.Fatalf("task run without per-task ToolSet fell back to the task-less %s", key)
		}
	}
}
