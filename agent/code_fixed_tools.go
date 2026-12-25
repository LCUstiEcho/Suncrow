package agent

import actool "github.com/Autumn-27/norma/tool"

// CodeFixedTool describes one capability an agent receives from code
// regardless of its `tools` table bindings: the SDK DefaultTools set (file
// tools + Bash + sleep), the conditionally injected WebFetch and the session
// scratch TodoWrite. The Agents page shows this list next to the bindable tools
// so operators can see what a binding change cannot turn off.
type CodeFixedTool struct {
	Name string `json:"name"`
	// Gate is empty when the tool is always injected; GateSandbox marks tools
	// that need SUNCROW_SANDBOX=off or a task sandbox context (SandboxRunInfo):
	// task runs and retests carry one, standalone chats do not.
	Gate string `json:"gate,omitempty"`
}

const GateSandbox = "sandbox"

// codeFixedGated reports whether a tool name is dropped from a run without a
// sandbox context while SUNCROW_SANDBOX=required.
func codeFixedGated(name string) bool {
	return name == "Bash" || name == "WebFetch"
}

// sdkDefaultToolNames returns the SDK DefaultTools names in registry order, so
// the reported list follows Norma upgrades instead of drifting from it.
func sdkDefaultToolNames() []string {
	tools := actool.DefaultTools()
	out := make([]string, 0, len(tools)+2)
	for _, t := range tools {
		out = append(out, t.Name())
	}
	return out
}

func codeFixedList(names ...string) []CodeFixedTool {
	out := make([]CodeFixedTool, 0, len(names))
	for _, n := range names {
		t := CodeFixedTool{Name: n}
		if codeFixedGated(n) {
			t.Gate = GateSandbox
		}
		out = append(out, t)
	}
	return out
}

// CodeFixedTools returns the code-side capabilities for agentKey. The set
// mirrors what the run constructors inject: planner gets the full SDK set plus
// WebFetch and TodoWrite; worker gets the SDK set without MultiEdit/Glob/Grep
// plus WebFetch and TodoWrite; every chat run (retester, pentest, custom
// agents) gets the full SDK set plus WebFetch when a sandbox context exists;
// auto, reporter, mainagent and triage carry no SDK base tools and only get the
// session scratch TodoWrite; goals gets none (its tools are code-built domain
// tools, not SDK base tools).
func CodeFixedTools(agentKey string) []CodeFixedTool {
	base := sdkDefaultToolNames()
	switch agentKey {
	case "goals":
		return []CodeFixedTool{}
	case "auto", "reporter", "mainagent", "triage":
		return codeFixedList("TodoWrite")
	case "worker":
		names := make([]string, 0, len(base)+2)
		for _, n := range base {
			if n == "MultiEdit" || n == "Glob" || n == "Grep" {
				continue
			}
			names = append(names, n)
		}
		names = append(names, "WebFetch", "TodoWrite")
		return codeFixedList(names...)
	default: // planner, retester, pentest and every custom chat agent
		names := append(append([]string{}, base...), "WebFetch", "TodoWrite")
		return codeFixedList(names...)
	}
}
