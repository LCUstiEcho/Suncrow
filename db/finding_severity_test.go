package db

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"
)

func TestFindingSeverityCanonicalizedAndValidatedOnInsert(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	tk, err := d.CreateTask("severity canonicalization", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)

	fid, err := d.AddFinding(tk.ID, 0, "xss", "Reflected XSS", "High", "summary", "poc", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFinding(fid)
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	if f.Severity != SeverityHigh {
		t.Fatalf("severity = %q, want high", f.Severity)
	}
	if _, err := d.AddFinding(tk.ID, 0, "xss", "Reflected XSS", "urgent", "summary", "poc", "worker", nil); !errors.Is(err, ErrFindingSeverityInvalid) {
		t.Fatalf("invalid severity error = %v, want ErrFindingSeverityInvalid", err)
	}
	if _, err := d.SetFindingSeverity(fid, "URGENT"); !errors.Is(err, ErrFindingSeverityInvalid) {
		t.Fatalf("SetFindingSeverity invalid error = %v, want ErrFindingSeverityInvalid", err)
	}
}

func TestChangeFindingSeverityCASNodeSyncAndAudit(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	tk, err := d.CreateTask("severity CAS", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)
	es := d.Exploration(tk.ExplorationID)
	nodeID, err := es.AddNode(KindFinding, map[string]any{"summary": "x", "severity": "medium"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := d.AddFinding(tk.ID, nodeID, "sqli", "SQL injection", "Medium", "summary", "poc", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	auditCount := func() int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM audit_events WHERE action='finding.severity.changed' AND target=$1`, "finding:"+strconv.FormatInt(fid, 10)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	res, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{
		FindingID: fid, Severity: "High", ExpectedSeverity: "medium",
		ActorType: "agent", ActorID: "agent:planner:task-1", Reason: "impact confirmed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Found || !res.Changed || res.Conflict || res.Previous != SeverityMedium || res.Current != SeverityHigh {
		t.Fatalf("unexpected result: %+v", res)
	}
	var severity, nodeSeverity string
	if err := d.QueryRow(`SELECT f.severity, n.payload->>'severity' FROM findings f JOIN exploration_nodes n ON n.id=f.node_id WHERE f.id=$1`, fid).
		Scan(&severity, &nodeSeverity); err != nil {
		t.Fatal(err)
	}
	if severity != SeverityHigh || nodeSeverity != SeverityHigh {
		t.Fatalf("severity=%q node=%q, want high/high", severity, nodeSeverity)
	}
	var actorType, actorID, before, after, reason string
	var actorUser sql.NullInt64
	var taskID sql.NullInt64
	if err := d.QueryRow(`SELECT actor_type, actor_id, actor_user_id, task_id, before->>'severity', after->>'severity', after->>'reason'
		FROM audit_events WHERE action='finding.severity.changed' AND target=$1`, "finding:"+strconv.FormatInt(fid, 10)).
		Scan(&actorType, &actorID, &actorUser, &taskID, &before, &after, &reason); err != nil {
		t.Fatal(err)
	}
	if actorType != "agent" || actorID != "agent:planner:task-1" || actorUser.Valid ||
		!taskID.Valid || taskID.Int64 != tk.ID || before != SeverityMedium || after != SeverityHigh || reason != "impact confirmed" {
		t.Fatalf("unexpected audit: actor=%s/%s(uid=%v) task=%v %s->%s reason=%q", actorType, actorID, actorUser, taskID, before, after, reason)
	}
	if auditCount() != 1 {
		t.Fatalf("audit rows = %d, want 1", auditCount())
	}

	same, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{FindingID: fid, Severity: "HIGH", ExpectedSeverity: "high", ActorType: "agent", ActorID: "a", Reason: "repeat"})
	if err != nil {
		t.Fatal(err)
	}
	if !same.Found || same.Changed || same.Conflict || same.Current != SeverityHigh {
		t.Fatalf("idempotent result: %+v", same)
	}
	if auditCount() != 1 {
		t.Fatalf("idempotent call wrote an audit row: %d", auditCount())
	}

	conflict, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{FindingID: fid, Severity: "low", ExpectedSeverity: "medium", ActorType: "agent", ActorID: "a", Reason: "stale"})
	if err != nil {
		t.Fatal(err)
	}
	if !conflict.Found || conflict.Changed || !conflict.Conflict || conflict.Current != SeverityHigh {
		t.Fatalf("conflict result: %+v", conflict)
	}
	if f, _ := d.GetFinding(fid); f == nil || f.Severity != SeverityHigh {
		t.Fatalf("conflict changed severity: %+v", f)
	}
	if auditCount() != 1 {
		t.Fatalf("conflict wrote an audit row: %d", auditCount())
	}

	missing, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{FindingID: 999000111222, Severity: "low", ExpectedSeverity: "low"})
	if err != nil || missing.Found {
		t.Fatalf("missing finding: res=%+v err=%v", missing, err)
	}
	if _, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{FindingID: fid, Severity: "urgent", ExpectedSeverity: "high"}); !errors.Is(err, ErrFindingSeverityInvalid) {
		t.Fatalf("invalid next error = %v", err)
	}
	if _, err := d.ChangeFindingSeverity(ctx, FindingSeverityChange{FindingID: fid, Severity: "low", ExpectedSeverity: "bogus"}); !errors.Is(err, ErrFindingSeverityInvalid) {
		t.Fatalf("invalid expected error = %v", err)
	}
}
