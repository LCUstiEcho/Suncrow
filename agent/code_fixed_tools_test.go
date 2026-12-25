package agent

import (
	"strings"
	"testing"
)

func fixedToolMap(tools []CodeFixedTool) map[string]string {
	out := make(map[string]string, len(tools))
	for _, t := range tools {
		out[t.Name] = t.Gate
	}
	return out
}

func sdkNameSet() map[string]bool {
	out := map[string]bool{}
	for _, n := range sdkDefaultToolNames() {
		out[n] = true
	}
	return out
}

// The reporter is a workflow-only report writer: it must not inherit the SDK
// base tools (file write, Bash, WebFetch), and no tools-table binding can add
// them back because they are not code-fixed for it.
func TestReporterHasNoCodeFixedBaseTools(t *testing.T) {
	sdk := sdkNameSet()
	for _, key := range []string{"reporter", "auto", "mainagent", "triage"} {
		got := fixedToolMap(CodeFixedTools(key))
		for name := range got {
			if sdk[name] || name == "WebFetch" {
				t.Errorf("%s must not have code-fixed base tool %s: %v", key, name, got)
			}
		}
		if _, ok := got["TodoWrite"]; !ok {
			t.Errorf("%s should still report the scratch TodoWrite: %v", key, got)
		}
	}
	if got := CodeFixedTools("goals"); len(got) != 0 {
		t.Fatalf("goals should have no code-fixed base tools, got %v", got)
	}
}

func TestCodeFixedToolsPerRole(t *testing.T) {
	sdk := sdkDefaultToolNames()
	planner := fixedToolMap(CodeFixedTools("planner"))
	for _, name := range append(append([]string{}, sdk...), "WebFetch", "TodoWrite") {
		if _, ok := planner[name]; !ok {
			t.Errorf("planner code-fixed list missing %s: %v", name, planner)
		}
	}
	if planner["Bash"] != GateSandbox || planner["WebFetch"] != GateSandbox {
		t.Errorf("planner Bash/WebFetch must be sandbox-gated: %v", planner)
	}
	if planner["Read"] != "" {
		t.Errorf("planner Read must not be gated: %v", planner)
	}

	worker := fixedToolMap(CodeFixedTools("worker"))
	for _, name := range []string{"MultiEdit", "Glob", "Grep"} {
		if _, ok := worker[name]; ok {
			t.Errorf("worker code-fixed list must not include %s: %v", name, worker)
		}
	}
	for _, name := range []string{"Read", "Write", "Edit", "LS", "Bash", "WebFetch", "TodoWrite"} {
		if _, ok := worker[name]; !ok {
			t.Errorf("worker code-fixed list missing %s: %v", name, worker)
		}
	}

	// retester, pentest and every custom chat agent share the chat base set.
	for _, key := range []string{"retester", "pentest", "my-custom-chat"} {
		chat := fixedToolMap(CodeFixedTools(key))
		for _, name := range append(append([]string{}, sdk...), "WebFetch", "TodoWrite") {
			if _, ok := chat[name]; !ok {
				t.Errorf("%s code-fixed list missing %s: %v", key, name, chat)
			}
		}
		if chat["Bash"] != GateSandbox || chat["WebFetch"] != GateSandbox {
			t.Errorf("%s Bash/WebFetch must be sandbox-gated: %v", key, chat)
		}
	}
}

// The code-fixed list must agree with what Chat() actually injects: always-on
// names appear, sandbox-gated ones are dropped without a sandbox context, and
// the reporter/auto runs carry none of the SDK base tools.
func TestCodeFixedToolsMatchChatInjection(t *testing.T) {
	requireSandboxForTest(t)
	workDir := t.TempDir()
	for _, key := range []string{"pentest", "my-custom-chat", "reporter", "auto"} {
		prov := &captureToolNamesProvider{}
		c := NewChatAgent(prov, "test-model", workDir, nil, 100000)
		if _, err := c.Chat(t.Context(), key, "conv-fixed-"+key, "hello", 1, 0, false, nil); err != nil {
			t.Fatal(err)
		}
		got := offeredTools(t, prov)
		for _, ft := range CodeFixedTools(key) {
			if ft.Gate != "" {
				if got[ft.Name] {
					t.Errorf("%s was offered sandbox-gated %s without a sandbox context (offered: %v)", key, ft.Name, got)
				}
				continue
			}
			if !got[ft.Name] {
				t.Errorf("%s was offered %v but its always-on fixed tool %s is missing", key, got, ft.Name)
			}
		}
		if key == "reporter" || key == "auto" {
			sdk := sdkNameSet()
			for name := range got {
				if sdk[name] || name == "WebFetch" {
					t.Errorf("%s chat was offered base tool %s (offered: %v)", key, name, got)
				}
			}
		}
	}
	if strings.Contains(chatSystem("reporter", workDir, workDir), "File output rules") {
		t.Errorf("reporter prompt should not carry the session file-output notice")
	}
}

// Every chat agent gets the code-owned output language rule now, including the
// reporter (whose prompt no longer hardcodes English).
func TestChatSystemAlwaysPinsOutputLanguage(t *testing.T) {
	t.Cleanup(func() { SetPromptOverride(nil) })
	SetPromptOverride(nil)
	for _, key := range []string{"auto", "pentest", "reporter", "retester", "my-custom-chat"} {
		if out := chatSystem(key, "/data", "/work"); !strings.Contains(out, outputLanguageRule) {
			t.Errorf("%s chat system prompt is missing the output language rule", key)
		}
	}
	if strings.Contains(ReporterDefaultPrompt, "Write in **English** throughout") {
		t.Errorf("reporter default prompt must not hardcode English")
	}
}

func TestUpgradeReporterPromptLanguage(t *testing.T) {
	legacy := strings.Replace(ReporterDefaultPrompt, reporterLanguageLine, legacyReporterLanguageLine, 1)
	if legacy == ReporterDefaultPrompt {
		t.Fatal("test fixture: default reporter prompt does not carry the new language line")
	}
	if next, changed := UpgradeReporterPromptLanguage(legacy); !changed || next != ReporterDefaultPrompt {
		t.Errorf("legacy prompt was not upgraded to the default text (changed=%v)", changed)
	}
	// Already upgraded / user-edited prompts stay untouched.
	if next, changed := UpgradeReporterPromptLanguage(ReporterDefaultPrompt); changed || next != ReporterDefaultPrompt {
		t.Errorf("already-upgraded prompt must not change again")
	}
	const edited = "my own reporter prompt with English instructions"
	if next, changed := UpgradeReporterPromptLanguage(edited); changed || next != edited {
		t.Errorf("user-edited prompt must not be rewritten: changed=%v", changed)
	}
}

// pentest is a chat-only assistant (§5.11): its prompt must not ask the model to
// use task-run tools. The names may appear once in the "what this conversation
// cannot do" disclaimer, never as an instruction to call them.
func TestPentestPromptIsChatOnly(t *testing.T) {
	for _, want := range []string{"not a task run", "spawn_task", "TodoWrite", "insert_assets", "ingest_asset_observations", "web_search"} {
		if !strings.Contains(pentestDefaultTmpl, want) {
			t.Errorf("pentest prompt is missing %q", want)
		}
	}
	for _, taskOnly := range []string{"report_finding", "list_findings", "ask_operator", "save_task_credential", "list_task_credentials", "prove_goal", "add_intent", "record_coverage"} {
		if n := strings.Count(pentestDefaultTmpl, taskOnly); n > 1 {
			t.Errorf("pentest prompt mentions task-only tool %q %d times — it should only appear in the unavailable disclaimer", taskOnly, n)
		}
	}
	if strings.Contains(pentestDefaultTmpl, "solo pentest agent") {
		t.Errorf("pentest prompt still describes itself as a task-style solo pentest agent")
	}
}

func TestUpgradePentestPrompt(t *testing.T) {
	legacy := legacyPentestPromptMarker + " ... old task-style instructions"
	if next, changed := UpgradePentestPrompt(legacy); !changed || next != pentestDefaultTmpl {
		t.Errorf("legacy pentest prompt was not upgraded (changed=%v)", changed)
	}
	if next, changed := UpgradePentestPrompt(pentestDefaultTmpl); changed || next != pentestDefaultTmpl {
		t.Errorf("current pentest prompt must not change again")
	}
	const edited = "operator's own pentest assistant prompt"
	if next, changed := UpgradePentestPrompt(edited); changed || next != edited {
		t.Errorf("user-edited pentest prompt must not be rewritten: changed=%v", changed)
	}
}
