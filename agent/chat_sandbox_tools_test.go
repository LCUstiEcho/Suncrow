package agent

import (
	"path/filepath"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

// Under SUNCROW_SANDBOX=required a standalone conversation has no task sandbox
// context, so Bash and WebFetch could only fail closed. The chat tool list must
// not offer them there.
func TestChatWithoutSandboxContextOmitsExecTools(t *testing.T) {
	requireSandboxForTest(t)
	workDir := t.TempDir()
	prov := &captureToolNamesProvider{}
	c := NewChatAgent(prov, "test-model", workDir, nil, 100000)
	if _, err := c.Chat(t.Context(), "pentest", "conv-nosandbox-1", "hello", 1, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	got := offeredTools(t, prov)
	for _, name := range []string{"Bash", "WebFetch"} {
		if got[name] {
			t.Errorf("a chat without a sandbox context was offered %s (offered: %v)", name, got)
		}
	}
	if !got["Read"] {
		t.Errorf("file tools should stay available without a sandbox (offered: %v)", got)
	}
}

// A retest chat runs with a SandboxRunInfo (TaskID retest-<id>): it is backed by
// the sandbox and keeps Bash and WebFetch.
func TestChatWithSandboxContextKeepsExecTools(t *testing.T) {
	requireSandboxForTest(t)
	root := t.TempDir()
	dir := filepath.Join(root, "tasks", "retest-1499")
	ctx := WithSandboxRunInfo(t.Context(), SandboxRunInfo{TaskID: "retest-1499", TaskDir: dir})
	prov := &captureToolNamesProvider{}
	c := NewChatAgent(prov, "test-model", root, nil, 100000)
	if _, err := c.Chat(ctx, db.FindingRetestAgentKey, "conv-1499", "hello", 1, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	got := offeredTools(t, prov)
	for _, name := range []string{"Bash", "WebFetch"} {
		if !got[name] {
			t.Errorf("a sandboxed retest chat lost %s (offered: %v)", name, got)
		}
	}
}

// With the sandbox off (local tooling allowed) nothing changes: a chat still
// gets Bash and WebFetch.
func TestChatWithoutSandboxRequiredKeepsExecTools(t *testing.T) {
	requireSandboxOffForTest(t)
	workDir := t.TempDir()
	prov := &captureToolNamesProvider{}
	c := NewChatAgent(prov, "test-model", workDir, nil, 100000)
	if _, err := c.Chat(t.Context(), "pentest", "conv-sandbox-off-1", "hello", 1, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	got := offeredTools(t, prov)
	for _, name := range []string{"Bash", "WebFetch"} {
		if !got[name] {
			t.Errorf("with the sandbox off a chat should keep %s (offered: %v)", name, got)
		}
	}
}
