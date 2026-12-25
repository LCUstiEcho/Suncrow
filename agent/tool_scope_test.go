package agent

import (
	"sort"
	"testing"
)

// explorationWrappedTools mirrors the tools built through
// ToolSet.readExpTool / writeExpTool / writeExpToolRaw (the handlers refuse
// without the task's exploration store). Adding a wrapped tool must also add it
// to taskRunTools.
var explorationWrappedTools = []string{
	"add_hint", "add_intent", "expand_digest", "get_finding_case", "get_intent_context",
	"get_worker_output", "get_worker_trace", "goal_met", "graph_overview", "kill_work",
	"list_facts", "list_finding_cases", "list_findings", "list_goals",
	"list_planning_continuations", "list_worker_traces", "node_detail", "prove_goal",
	"record_capability", "record_fact", "report_planning_wait", "review_finding_case",
	"search_all_worker_traces", "steer_work", "suggest_finding_case_detach",
	"suggest_finding_case_merge", "upsert_hypothesis",
}

func TestTaskRunScopeCoversExplorationWrappedTools(t *testing.T) {
	for _, key := range explorationWrappedTools {
		if !IsTaskRunTool(key) {
			t.Errorf("%s is wrapped by needExploration but not classified task-run", key)
		}
	}
	if got, want := len(TaskRunToolKeys()), len(taskRunTools); got != want {
		t.Fatalf("TaskRunToolKeys=%d, map=%d", got, want)
	}
}

func TestTasklessChatDefaultsNeverBindTaskRunTools(t *testing.T) {
	defs := builtinToolsByAgent()
	for _, agentKey := range []string{"auto", "pentest"} {
		for _, tool := range defs[agentKey] {
			sc, ok := BuiltinToolScope(tool.Name())
			if !ok {
				t.Errorf("%s default-bound tool %s has no scope classification", agentKey, tool.Name())
			}
			if sc.Scope == ToolScopeTaskRun {
				t.Errorf("%s default binding includes task-run tool %s", agentKey, tool.Name())
			}
		}
	}
}

func TestToolScopeMetadataIsConsistent(t *testing.T) {
	seen := map[string]string{}
	add := func(keys []string, scope string) {
		for _, k := range keys {
			if prev, dup := seen[k]; dup {
				t.Errorf("%s classified twice: %s and %s", k, prev, scope)
			}
			seen[k] = scope
		}
	}
	taskKeys := make([]string, 0, len(taskRunTools))
	for k := range taskRunTools {
		taskKeys = append(taskKeys, k)
	}
	adminKeys := make([]string, 0, len(globalAdminTools))
	for k := range globalAdminTools {
		adminKeys = append(adminKeys, k)
	}
	chatKeys := make([]string, 0, len(chatCapableTools))
	for k := range chatCapableTools {
		chatKeys = append(chatKeys, k)
	}
	sort.Strings(taskKeys)
	sort.Strings(adminKeys)
	sort.Strings(chatKeys)
	add(taskKeys, ToolScopeTaskRun)
	add(adminKeys, ToolScopeGlobalAdmin)
	add(chatKeys, ToolScopeChatCapable)

	if _, ok := BuiltinToolScope("report_finding"); !ok {
		t.Fatal("report_finding must be classified")
	}
	if _, ok := BuiltinToolScope("definitely_not_a_tool"); ok {
		t.Fatal("unknown keys must not be classified")
	}
	if !IsDestructiveTool("delete_assets_by_host") || !IsDestructiveTool("kill_work") {
		t.Fatal("destructive tools missing the flag")
	}
}
