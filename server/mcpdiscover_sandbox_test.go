package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

func withSandboxRequired(t *testing.T) {
	t.Helper()
	prev := agent.CurrentSandboxExecutor()
	agent.SetSandboxExecutor(&agent.SandboxExecutor{Mode: sandbox.ModeRequired})
	t.Cleanup(func() { agent.SetSandboxExecutor(prev) })
}

// The panel must never start a stdio MCP process in required mode. The canary
// command would create a file if connectMCP reached it; the guard returns before
// the process is spawned.
func TestSandboxSkipsStdioMCPDiscovery(t *testing.T) {
	withSandboxRequired(t)
	dir := t.TempDir()
	canary := filepath.Join(dir, "stdio-mcp-ran")
	args, _ := json.Marshal([]string{"-c", "touch " + canary})
	m := &db.MCPServer{Name: "t-sandbox-stdio", Transport: "stdio", Command: "sh", Args: args, Enabled: true}
	s := &Server{}
	err := s.discoverAndCacheMCP(context.Background(), m)
	if err == nil || !strings.Contains(err.Error(), "SUNCROW_SANDBOX=required") {
		t.Fatalf("discovery error = %v, want the sandbox refusal", err)
	}
	if _, statErr := os.Stat(canary); statErr == nil {
		t.Fatal("stdio MCP command ran on the panel in required mode")
	}
}

func TestSandboxMCPToolGuardsStdioOnly(t *testing.T) {
	withSandboxRequired(t)
	for _, tc := range []struct {
		transport string
		blocked   bool
	}{
		{"", true},
		{"stdio", true},
		{"http", false},
		{"sse", false},
	} {
		if got := sandboxBlocksStdioMCP(&db.MCPServer{Transport: tc.transport}); got != tc.blocked {
			t.Errorf("transport %q blocked=%v, want %v", tc.transport, got, tc.blocked)
		}
	}
}

func TestSandboxRemoteMCPRequiresExplicitTrust(t *testing.T) {
	withSandboxRequired(t)
	for _, tc := range []struct {
		name    string
		server  db.MCPServer
		blocked bool
	}{
		{"http-untrusted", db.MCPServer{Transport: "http"}, true},
		{"sse-untrusted", db.MCPServer{Transport: "sse"}, true},
		{"http-trusted", db.MCPServer{Transport: "http", TrustedExternal: true}, false},
		{"sse-trusted", db.MCPServer{Transport: "sse", TrustedExternal: true}, false},
		{"stdio-handled-elsewhere", db.MCPServer{Transport: "stdio"}, false},
	} {
		if got := sandboxBlocksRemoteMCP(&tc.server); got != tc.blocked {
			t.Errorf("%s: blocked=%v, want %v", tc.name, got, tc.blocked)
		}
	}
	prev := agent.CurrentSandboxExecutor()
	agent.SetSandboxExecutor(&agent.SandboxExecutor{Mode: sandbox.ModeOff})
	t.Cleanup(func() { agent.SetSandboxExecutor(prev) })
	if sandboxBlocksRemoteMCP(&db.MCPServer{Transport: "http"}) {
		t.Error("sandbox=off blocked an untrusted remote MCP")
	}
}

func TestSandboxCreateMCPRejectsStdio(t *testing.T) {
	withSandboxRequired(t)
	tool := (&Server{}).toolCreateMCP()
	res, err := tool.Call(context.Background(), json.RawMessage(`{"name":"t-stdio","transport":"stdio","command":"sh"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "SUNCROW_SANDBOX=required") {
		t.Fatalf("create_mcp result = %q, want the sandbox refusal", res.Flatten())
	}
}
