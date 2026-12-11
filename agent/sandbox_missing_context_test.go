package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

// TestExecInSandboxMissingContextIsNotRunnerUnavailable covers the error-
// reporting slice of issue #805: a standalone chat agent's Bash call fails
// with "sandbox runner unavailable: missing task sandbox context" even when
// the runner is healthy, sending operators debugging a service that was never
// called. Missing execution context is a different failure category and must
// be reported as such.
func TestExecInSandboxMissingContextIsNotRunnerUnavailable(t *testing.T) {
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired})
	t.Cleanup(func() { SetSandboxExecutor(nil) })

	// No SandboxRunInfo on the context: the standalone chat path (issue #805).
	_, err := ExecInSandbox(context.Background(), []string{"true"}, "", 1000, nil)
	if err == nil {
		t.Fatal("missing sandbox context must fail closed")
	}
	if !errors.Is(err, sandbox.ErrMissingSandboxContext) {
		t.Fatalf("missing context must match ErrMissingSandboxContext, got %v", err)
	}
	if sandbox.IsUnavailable(err) {
		t.Fatalf("missing context is not a runner-outage: IsUnavailable must be false, got %v", err)
	}

	// Context present but runner gone: still classified as runner-unavailable,
	// so the two failure categories stay distinguishable.
	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{TaskID: "42"})
	_, err = ExecInSandbox(ctx, []string{"true"}, "", 1000, nil)
	if err == nil || !sandbox.IsUnavailable(err) {
		t.Fatalf("nil runner with task context must stay runner-unavailable, got %v", err)
	}
	if errors.Is(err, sandbox.ErrMissingSandboxContext) {
		t.Fatalf("runner-outage must not match ErrMissingSandboxContext, got %v", err)
	}
}

// TestSandboxBashToolMissingContextGuidesOperator: in required mode the Bash
// tool must tell the model WHY execution is impossible and to stop retrying,
// instead of a generic failure it will retry while burning LLM turns (#805).
func TestSandboxBashToolMissingContextGuidesOperator(t *testing.T) {
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired})
	t.Cleanup(func() { SetSandboxExecutor(nil) })

	tool := &sandboxBashTool{}
	in, _ := json.Marshal(map[string]any{"command": "true"})
	res, err := tool.Call(context.Background(), in, &actool.ToolContext{})
	if err != nil {
		t.Fatalf("tool call returned Go error: %v", err)
	}
	text := strings.ToLower(res.Flatten())
	if !strings.Contains(text, "context") {
		t.Fatalf("error must name the missing execution context, got %q", res.Flatten())
	}
	if !strings.Contains(text, "task") {
		t.Fatalf("error must point at the supported workflow (run as a task), got %q", res.Flatten())
	}
	if strings.Contains(text, "runner unavailable") {
		t.Fatalf("error must not blame the runner for a context problem, got %q", res.Flatten())
	}
}

type captureExecRunner struct {
	req sandbox.ExecRequest
}

func (r *captureExecRunner) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	r.req = req
	return sandbox.ExecResponse{ExitCode: 0, Stdout: "ok"}, nil
}

// TestSandboxBashToolForwardsToolUseID ensures the runner sees a stable
// idempotency key derived from the model's tool-use block.
func TestSandboxBashToolForwardsToolUseID(t *testing.T) {
	runner := &captureExecRunner{}
	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired, Runner: runner})
	t.Cleanup(func() { SetSandboxExecutor(nil) })

	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{TaskID: "42"})
	in, _ := json.Marshal(map[string]any{"command": "true"})
	tool := &sandboxBashTool{}
	if _, err := tool.Call(ctx, in, &actool.ToolContext{ToolUseID: "toolu_123"}); err != nil {
		t.Fatalf("tool call returned Go error: %v", err)
	}
	if runner.req.ExecID != "toolu_123" {
		t.Fatalf("exec_id = %q, want toolu_123", runner.req.ExecID)
	}
}
