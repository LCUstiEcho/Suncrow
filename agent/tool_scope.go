package agent

// Tool scope metadata for the bindable system-tool catalog. It is code-owned
// and read-only: it never changes tool resolution or bindability. It exists so
// the tools page and the agent editor can tell an operator where a binding can
// actually work (a task-run tool bound to a taskless chat agent fails or
// returns nothing on every call) and which tools change panel-wide state.
const (
	// ToolScopeChatCapable tools work in a standalone chat run (no task context).
	ToolScopeChatCapable = "chat-capable"
	// ToolScopeTaskRun tools need a task/workflow run context: TaskID > 0, the
	// task's exploration store, or the task worker's run directory. A taskless
	// chat agent that binds one gets a failed or empty result on every call.
	ToolScopeTaskRun = "task-run"
	// ToolScopeGlobalAdmin tools change panel-wide state shared by every task
	// and conversation (skills, custom tools, MCP servers, company scopes,
	// the global asset library).
	ToolScopeGlobalAdmin = "global-admin"
)

// ToolScope is the metadata GET /api/tools adds to each classified builtin row.
type ToolScope struct {
	Scope       string `json:"scope"`
	Destructive bool   `json:"destructive,omitempty"`
	Note        string `json:"note,omitempty"`
}

const (
	taskRunExpNote     = "requires the current task's exploration graph"
	taskRunFindingNote = "requires a task run and the task's finding/traffic scope"
	taskRunWorkerNote  = "requires the task worker run directory"
	taskRunTrafficNote = "requires the current task's traffic scope"
	taskRunAccessNote  = "requires a task run context (RunInfo.TaskID)"
	taskRunRetestNote  = "only bound to the retester workflow session"
)

// taskRunTools maps every system tool that cannot work outside a task or
// workflow run context to a short reason shown as the badge tooltip. Keep it in
// sync with the handlers: the exploration-graph list matches the tools built
// through ToolSet.readExpTool/writeExpTool/writeExpToolRaw, the rest carry
// their own TaskID/run-directory/session guard (TestToolScopeCoversCatalog
// fails when a wrapped tool is missing here).
var taskRunTools = map[string]string{
	// ToolSet.readExpTool / writeExpTool / writeExpToolRaw (task exploration store).
	"add_hint":                    taskRunExpNote,
	"add_intent":                  taskRunExpNote,
	"expand_digest":               taskRunExpNote,
	"get_finding_case":            taskRunExpNote,
	"get_intent_context":          taskRunExpNote,
	"get_worker_output":           taskRunExpNote,
	"get_worker_trace":            taskRunExpNote,
	"goal_met":                    taskRunExpNote,
	"graph_overview":              taskRunExpNote,
	"kill_work":                   taskRunExpNote,
	"list_facts":                  taskRunExpNote,
	"list_finding_cases":          taskRunExpNote,
	"list_findings":               taskRunExpNote,
	"list_goals":                  taskRunExpNote,
	"list_planning_continuations": taskRunExpNote,
	"list_worker_traces":          taskRunExpNote,
	"node_detail":                 taskRunExpNote,
	"prove_goal":                  taskRunExpNote,
	"record_capability":           taskRunExpNote,
	"record_fact":                 taskRunExpNote,
	"report_planning_wait":        taskRunExpNote,
	"review_finding_case":         taskRunExpNote,
	"search_all_worker_traces":    taskRunExpNote,
	"steer_work":                  taskRunExpNote,
	"suggest_finding_case_detach": taskRunExpNote,
	"suggest_finding_case_merge":  taskRunExpNote,
	"upsert_hypothesis":           taskRunExpNote,
	// Finding / traffic tools with their own task-context guards.
	"report_finding":        taskRunFindingNote,
	"update_finding_report": taskRunFindingNote,
	"get_finding_traffic":   taskRunFindingNote,
	"bind_finding_traffic":  taskRunFindingNote,
	"set_finding_severity":  taskRunFindingNote,
	// Task credentials and operator questions.
	"ask_operator":          taskRunAccessNote,
	"inspect_image":         taskRunAccessNote,
	"solve_captcha":         taskRunAccessNote,
	"save_task_credential":  taskRunAccessNote,
	"list_task_credentials": taskRunAccessNote,
	// A13 access plane: every access_* handler refuses without RunInfo.TaskID.
	"access_list":                taskRunAccessNote,
	"access_get":                 taskRunAccessNote,
	"access_exec":                taskRunAccessNote,
	"access_c2_task":             taskRunAccessNote,
	"access_c2_list":             taskRunAccessNote,
	"access_c2_listener_start":   taskRunAccessNote,
	"access_c2_listener_stop":    taskRunAccessNote,
	"access_c2_payload_generate": taskRunAccessNote,
	"access_c2_payload_delete":   taskRunAccessNote,
	"access_c2_payload_stage":    taskRunAccessNote,
	"access_file_list":           taskRunAccessNote,
	"access_file_read":           taskRunAccessNote,
	"access_file_write":          taskRunAccessNote,
	"access_download":            taskRunAccessNote,
	"access_upload":              taskRunAccessNote,
	// Task-scoped scope/coverage ledger.
	"add_task_scope":       taskRunAccessNote,
	"list_untested_assets": taskRunAccessNote,
	"record_coverage":      taskRunAccessNote,
	// Scan-plane tools: attributed to the current task.
	"create_scan_job":    taskRunAccessNote,
	"get_scan_status":    taskRunAccessNote,
	"list_scan_results":  taskRunAccessNote,
	"ingest_scan_output": taskRunWorkerNote,
	"ingest_bbot":        taskRunWorkerNote,
	// Asset priority ledger (task context).
	"list_priority_entries":    taskRunAccessNote,
	"get_priority_explanation": taskRunAccessNote,
	"record_priority_decision": taskRunAccessNote,
	// Asset-plane reads are scoped to the task's approved company scope.
	"get_asset_plane_item":     taskRunAccessNote,
	"get_asset_plane_overview": taskRunAccessNote,
	"search_asset_plane":       taskRunAccessNote,
	// Traffic analysis reads TaskID through readTaskID.
	"traffic_surface":       taskRunTrafficNote,
	"traffic_signals":       taskRunTrafficNote,
	"traffic_access_gaps":   taskRunTrafficNote,
	"traffic_object_flow":   taskRunTrafficNote,
	"traffic_ai_surface":    taskRunTrafficNote,
	"traffic_blind_diff":    taskRunTrafficNote,
	"traffic_identity_diff": taskRunTrafficNote,
	// Ghidra sidecar tools upload from the task worker's run directory.
	"ghidra_status":         taskRunWorkerNote,
	"ghidra_analyze":        taskRunWorkerNote,
	"ghidra_job":            taskRunWorkerNote,
	"ghidra_functions":      taskRunWorkerNote,
	"ghidra_decompile":      taskRunWorkerNote,
	"ghidra_strings":        taskRunWorkerNote,
	"ghidra_attack_surface": taskRunWorkerNote,
	// Retest tools read the retest conversation record; a plain chat has none.
	"get_finding_retest_context":   taskRunRetestNote,
	"record_finding_retest_result": taskRunRetestNote,
	// Per-task coordination state.
	"task_brief":     taskRunAccessNote,
	"lease_status":   taskRunAccessNote,
	"wait_for_lease": taskRunAccessNote,
}

// globalAdminTools change panel-wide state shared by every task/conversation.
var globalAdminTools = map[string]string{
	"add_company_scope":     "adds a company and its asset scope to the global asset library",
	"delete_assets_by_host": "hard-deletes assets from the global asset library",
	"create_skill":          "writes a new Skill into the shared skills directory",
	"update_skill_file":     "edits a shared Skill file",
	"create_custom_tool":    "creates a custom tool that every agent can be bound to",
	"update_custom_tool":    "edits a custom tool definition",
	"create_mcp":            "registers an MCP server in the panel",
	"update_mcp":            "edits an MCP server in the panel",
}

var destructiveTools = map[string]bool{
	"delete_assets_by_host":    true,
	"kill_work":                true,
	"access_c2_payload_delete": true,
}

// chatCapableTools work in a standalone chat run (no task context). Anything
// absent from all three maps is unclassified (e.g. removed legacy rows) and the
// API omits the scope for it.
var chatCapableTools = map[string]bool{
	// Cross-task orchestration: these take task_id explicitly.
	"list_tasks":                true,
	"list_llm_profiles":         true,
	"spawn_task":                true,
	"pause_task":                true,
	"get_task_graph":            true,
	"list_task_findings":        true,
	"add_task_hint":             true,
	"get_task_worker_trace":     true,
	"list_task_worker_traces":   true,
	"search_task_worker_traces": true,
	"get_task_node_detail":      true,
	// Platform diagnostics.
	"mcp_status": true,
	// Global asset store (chat-usable reads; writes stay inside the approved company scope).
	"list_assets":               true,
	"get_asset_context":         true,
	"insert_assets":             true,
	"ingest_asset_observations": true,
	"list_companies":            true,
	// Goals: a taskless chat passes task_id explicitly.
	"set_goals":       true,
	"set_constraints": true,
	// Reference knowledge base.
	"knowledge_lookup": true,
	// Scan profiles are shared read-only panel configuration (no task context).
	"list_scan_profiles": true,
	// Traffic lookup is global (no TaskID gate); the capture switch gates injection.
	"traffic_search":   true,
	"traffic_get":      true,
	"traffic_blob":     true,
	"traffic_messages": true,
}

// BuiltinToolScope classifies one system tool key. ok=false means the key is
// not a current builtin tool (for example a removed legacy row in an old DB).
func BuiltinToolScope(key string) (ToolScope, bool) {
	if note, ok := taskRunTools[key]; ok {
		return ToolScope{Scope: ToolScopeTaskRun, Destructive: destructiveTools[key], Note: note}, true
	}
	if note, ok := globalAdminTools[key]; ok {
		return ToolScope{Scope: ToolScopeGlobalAdmin, Destructive: destructiveTools[key], Note: note}, true
	}
	if chatCapableTools[key] {
		return ToolScope{Scope: ToolScopeChatCapable, Destructive: destructiveTools[key]}, true
	}
	return ToolScope{}, false
}

// TaskRunToolKeys returns every key classified task-run (for contract tests).
func TaskRunToolKeys() []string {
	out := make([]string, 0, len(taskRunTools))
	for k := range taskRunTools {
		out = append(out, k)
	}
	return out
}

// IsTaskRunTool reports whether binding key to a taskless chat agent cannot
// work at runtime.
func IsTaskRunTool(key string) bool {
	_, ok := taskRunTools[key]
	return ok
}

// IsDestructiveTool reports whether key is flagged destructive in the catalog.
func IsDestructiveTool(key string) bool {
	return destructiveTools[key]
}
