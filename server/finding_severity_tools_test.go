package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

func severityCall(t *testing.T, tool actool.CoreTool, ctx context.Context, tc *actool.ToolContext, input any) (string, bool) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	r, err := tool.Call(ctx, raw, tc)
	if err != nil {
		t.Fatalf("set_finding_severity: %v", err)
	}
	return r.Flatten(), r.IsError
}

func TestSetFindingSeverityToolCASOwnershipAndAudit(t *testing.T) {
	s, initial, request := trafficEvidenceServer(t)
	pg := s.m.pg
	s.seedFindingSeverityTools()

	var rawAgents []byte
	if err := pg.QueryRow(`SELECT agents FROM tools WHERE key='set_finding_severity'`).Scan(&rawAgents); err != nil {
		t.Fatal(err)
	}
	var agents []string
	if err := json.Unmarshal(rawAgents, &agents); err != nil {
		t.Fatal(err)
	}
	bindings := map[string]bool{}
	for _, a := range agents {
		bindings[a] = true
	}
	for _, want := range []string{"reporter", "planner", "mainagent"} {
		if !bindings[want] {
			t.Fatalf("set_finding_severity missing default binding %q (agents=%v)", want, agents)
		}
	}
	for _, unwanted := range []string{"auto", "worker", "pentest", "triage"} {
		if bindings[unwanted] {
			t.Fatalf("set_finding_severity must not default-bind %q (agents=%v)", unwanted, agents)
		}
	}

	f, err := pg.GetFinding(initial.FindingID)
	if err != nil || f == nil || f.TaskID == nil {
		t.Fatal(f, err)
	}
	tid := *f.TaskID
	tool := s.toolSetFindingSeverity()
	tc := &actool.ToolContext{AgentID: "planner"}
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: tid})
	input := func(sev, expected, reason string) map[string]any {
		return map[string]any{"finding_id": f.ID, "severity": sev, "expected_severity": expected, "reason": reason}
	}

	if _, isErr := severityCall(t, tool, context.Background(), tc, input("high", "low", "manual chat")); !isErr {
		t.Fatal("manual chat without a task context must be refused")
	}
	out, isErr := severityCall(t, tool, ctx, tc, input("High", "LOW", "impact confirmed"))
	if isErr {
		t.Fatalf("valid severity call failed: %s", out)
	}
	var result struct {
		FindingID        int64  `json:"finding_id"`
		PreviousSeverity string `json:"previous_severity"`
		Severity         string `json:"severity"`
		Changed          bool   `json:"changed"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(out, err)
	}
	if result.FindingID != f.ID || result.PreviousSeverity != db.SeverityLow || result.Severity != db.SeverityHigh || !result.Changed {
		t.Fatalf("unexpected result: %+v", result)
	}
	stored, _ := pg.GetFinding(f.ID)
	if stored == nil || stored.Severity != db.SeverityHigh {
		t.Fatalf("db severity = %+v", stored)
	}
	auditCount := func() int {
		var n int
		if err := pg.QueryRow(`SELECT count(*) FROM audit_events WHERE action='finding.severity.changed' AND target=$1`,
			fmt.Sprintf("finding:%d", f.ID)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if auditCount() != 1 {
		t.Fatalf("audit rows = %d, want 1", auditCount())
	}
	var actorType, actorID, after, reason string
	if err := pg.QueryRow(`SELECT actor_type, actor_id, after->>'severity', after->>'reason' FROM audit_events
		WHERE action='finding.severity.changed' AND target=$1 ORDER BY id DESC LIMIT 1`, fmt.Sprintf("finding:%d", f.ID)).
		Scan(&actorType, &actorID, &after, &reason); err != nil {
		t.Fatal(err)
	}
	if actorType != "agent" || actorID != fmt.Sprintf("agent:planner:task-%d", tid) || after != db.SeverityHigh || reason != "impact confirmed" {
		t.Fatalf("audit actor=%s/%s after=%s reason=%q", actorType, actorID, after, reason)
	}

	if out, isErr := severityCall(t, tool, ctx, tc, input("high", "low", "stale expected")); !isErr || !strings.Contains(out, "conflict") || !strings.Contains(out, `"high"`) {
		t.Fatalf("stale expected_severity must conflict with the current value: isErr=%v out=%s", isErr, out)
	}
	if out, isErr := severityCall(t, tool, ctx, tc, input("HIGH", "high", "repeat")); isErr || !strings.Contains(out, `"changed":false`) {
		t.Fatalf("same severity must be an idempotent no-op: isErr=%v out=%s", isErr, out)
	}
	if auditCount() != 1 {
		t.Fatalf("conflict/idempotent calls wrote an audit row: %d", auditCount())
	}

	if out, isErr := severityCall(t, tool, ctx, tc, input("high", "high", "")); !isErr || !strings.Contains(out, "reason") {
		t.Fatalf("empty reason must be refused: isErr=%v out=%s", isErr, out)
	}
	triageCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: tid, TaskMode: db.TaskModeTriage})
	if out, isErr := severityCall(t, tool, triageCtx, tc, input("low", "high", "triage")); !isErr || !strings.Contains(out, "triage") {
		t.Fatalf("triage must be refused: isErr=%v out=%s", isErr, out)
	}

	other, err := s.m.CreateTask("severity other task", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherID, _ := strconv.ParseInt(other.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(otherID) })
	otherCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: otherID})
	if out, isErr := severityCall(t, tool, otherCtx, tc, input("low", "high", "cross task")); !isErr || !strings.Contains(out, "another task") {
		t.Fatalf("cross-task severity change must be refused: isErr=%v out=%s", isErr, out)
	}

	// The human HTTP path shares the same mutation and now accepts "High".
	rec := request("PATCH", fmt.Sprintf("/api/exploration/findings/%d", f.ID), `{"severity":"Medium"}`)
	if rec.Code != 200 {
		t.Fatalf("PATCH severity status=%d body=%s", rec.Code, rec.Body.String())
	}
	if f, _ := pg.GetFinding(f.ID); f == nil || f.Severity != db.SeverityMedium {
		t.Fatalf("HTTP PATCH did not persist medium: %+v", f)
	}
	if auditCount() != 2 {
		t.Fatalf("HTTP severity change audit rows = %d, want 2", auditCount())
	}
	if rec := request("PATCH", fmt.Sprintf("/api/exploration/findings/%d", f.ID), `{"severity":"urgent"}`); rec.Code != 400 {
		t.Fatalf("invalid HTTP severity status=%d body=%s", rec.Code, rec.Body.String())
	}
}
