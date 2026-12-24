package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

func TestMCPStatusScopedToCallerVisibilityAndSanitized(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	pg := s.m.pg

	visible := &db.MCPServer{Name: "visible-mcp", Transport: "http", URL: "https://mcp.example/mcp", Enabled: true}
	hidden := &db.MCPServer{Name: "hidden-mcp", Transport: "http", URL: "https://other.example/mcp", Enabled: true}
	vid, err := pg.SaveMCP(visible)
	if err != nil {
		t.Fatal(err)
	}
	hid, err := pg.SaveMCP(hidden)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteMCP(vid); _ = pg.DeleteMCP(hid) })
	if err := pg.UpdateMCPHealth(vid, false, `connect: Post "https://user:pw@mcp.example/mcp?token=SECRET-TOKEN": dial tcp: lookup mcp.example: no such host api_key=SECRET-KEY`); err != nil {
		t.Fatal(err)
	}
	if err := pg.UpdateMCPHealth(hid, false, "connect: remote said HIDDEN-SECRET-ERROR"); err != nil {
		t.Fatal(err)
	}

	worker, err := pg.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent: %v %v", worker, err)
	}
	if err := pg.SetAgentVisibilityKind(worker.ID, "mcp", []int64{vid}); err != nil {
		t.Fatal(err)
	}

	workerCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "worker"})
	res, err := s.toolMCPStatus().Call(workerCtx, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := res.Flatten()
	if !strings.Contains(out, "visible-mcp") {
		t.Fatalf("worker lacks its visible server: %s", out)
	}
	if strings.Contains(out, "hidden-mcp") || strings.Contains(out, "HIDDEN-SECRET-ERROR") {
		t.Fatalf("worker sees an MCP server it has no visibility for: %s", out)
	}
	for _, leak := range []string{"SECRET-TOKEN", "SECRET-KEY", "user:pw", "?token"} {
		if strings.Contains(out, leak) {
			t.Fatalf("connect error leaked %q to the model: %s", leak, out)
		}
	}
	if !strings.Contains(out, "mcp.example") {
		t.Fatalf("sanitized error should keep the host for diagnosis: %s", out)
	}

	// auto is the platform MCP manager: it keeps the full, sanitized view.
	autoCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "auto"})
	res, err = s.toolMCPStatus().Call(autoCtx, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	autoOut := res.Flatten()
	if !strings.Contains(autoOut, "hidden-mcp") || !strings.Contains(autoOut, "visible-mcp") {
		t.Fatalf("auto should see every configured MCP server: %s", autoOut)
	}
	for _, leak := range []string{"SECRET-TOKEN", "SECRET-KEY", "user:pw", "?token"} {
		if strings.Contains(autoOut, leak) {
			t.Fatalf("auto output still leaks %q: %s", leak, autoOut)
		}
	}

	// No agent run context: see nothing rather than the global list.
	res, err = s.toolMCPStatus().Call(context.Background(), json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := res.Flatten(); strings.Contains(out, "visible-mcp") || strings.Contains(out, "hidden-mcp") {
		t.Fatalf("context without an agent key must not list MCP servers: %s", out)
	}
}
