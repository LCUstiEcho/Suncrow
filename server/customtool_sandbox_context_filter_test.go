package server

import (
	"context"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
)

// Under SUNCROW_SANDBOX=required a run without a task sandbox context can never
// execute a custom command/script/http tool (ExecInSandbox fails closed and the
// task egress policy denies every URL). hostTools must not offer them — neither
// in the callable list nor as deferred names — while a run carrying the context
// keeps them, and the sandbox-off mode is unchanged.
func TestHostToolsOmitSandboxCustomToolsWithoutRunContext(t *testing.T) {
	pg := openToolsPG(t)
	t.Setenv("AGENT_CORE_DISABLE_INTERACTIVE_SHELL", "1")
	wireTools(pg, nil)
	t.Cleanup(func() { agent.SetToolResolve(nil) })
	s := &Server{m: &Manager{pg: pg}}

	row := customHTTPToolRow(t, pg, "sec_http_ctx_filter_probe", "http://127.0.0.1:1/")
	// Mark it deferred so the deferred advertisement path is exercised too.
	row.Deferred = true
	if err := pg.UpdateCustomTool(row); err != nil {
		t.Fatalf("mark deferred: %v", err)
	}

	// Sandbox off: unchanged — every run gets the custom tool.
	prev := agent.CurrentSandboxExecutor()
	agent.SetSandboxExecutor(nil)
	t.Cleanup(func() { agent.SetSandboxExecutor(prev) })
	offTools, offDeferred := s.hostTools(context.Background())
	if _, ok := names(offTools)[row.Key]; !ok {
		t.Fatalf("sandbox off: custom tool %s missing from the callable tools", row.Key)
	}
	if _, ok := offDeferred[row.Key]; !ok {
		t.Fatalf("sandbox off: custom tool %s missing from the deferred advertisement", row.Key)
	}

	// Required, no sandbox run context (ordinary conversation / manual chat).
	sandboxRequired(t)
	plainTools, plainDeferred := s.hostTools(context.Background())
	if _, ok := names(plainTools)[row.Key]; ok {
		t.Fatalf("required chat without a sandbox context was offered %s", row.Key)
	}
	if _, ok := plainDeferred[row.Key]; ok {
		t.Fatalf("required chat without a sandbox context advertised deferred %s", row.Key)
	}

	// Required with a task sandbox context: task runs keep the tool.
	sandboxTools, sandboxDeferred := s.hostTools(sandboxCtx([]string{"allowed.example"}, nil))
	if _, ok := names(sandboxTools)[row.Key]; !ok {
		t.Fatalf("sandboxed task run lost custom tool %s", row.Key)
	}
	if _, ok := sandboxDeferred[row.Key]; !ok {
		t.Fatalf("sandboxed task run lost deferred custom tool %s", row.Key)
	}
}
