package postex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

type fakeTransport struct {
	probe ProbeResult
	exec  ExecResult
	err   error
	last  string
}

func (f *fakeTransport) Probe(context.Context, *db.WebShellConnection, *Runtime, DialContextFunc) (ProbeResult, error) {
	if f.err != nil {
		return ProbeResult{}, f.err
	}
	return f.probe, nil
}

func (f *fakeTransport) Exec(_ context.Context, _ *db.WebShellConnection, _ *Runtime, command string, _ DialContextFunc) (ExecResult, error) {
	f.last = command
	if f.err != nil {
		return ExecResult{}, f.err
	}
	res := f.exec
	if res.Output == "" {
		res.Output = "ok"
	}
	if res.OutputSHA256 == "" {
		res.OutputSHA256 = "hash"
	}
	if res.Bytes == 0 {
		res.Bytes = int64(len(res.Output))
	}
	return res, nil
}

func openPG(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("SUNCROW_PG_DSN")
	if dsn == "" {
		t.Skip("SUNCROW_PG_DSN is not set")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestWebShellExecPipelineAndIdempotency(t *testing.T) {
	d := openPG(t)
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	before, err := d.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetAccessPlaneConfig(before) })
	if err := d.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Postex PG %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	const port = 18080
	host := fmt.Sprintf("postex-%d.example.test", suffix)
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, port, company_id, url)
VALUES ('subdomain',$2,'example.test',$3,$1,$4)
RETURNING id`, companyID, host, port, fmt.Sprintf("http://%s:%d/shell.php", host, port)).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions("postex pipeline", "goal", db.TaskCreateOptions{
		Name: fmt.Sprintf("postex-pipeline-%d", suffix), CompanyIDs: []int64{companyID}, TargetGate: boolPtr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-time.Minute)
	if _, err := d.Authorizations().Create(ctx, companyID, db.CompanyAuthorizationCreate{
		AuthorizedBy:     "tester",
		AuthorizationRef: fmt.Sprintf("ref-%d", suffix),
		StartsAt:         now,
		EndsAt:           now.Add(24 * time.Hour),
	}, "tester"); err != nil {
		t.Fatal(err)
	}
	conn, err := d.CreateWebShellConnection(ctx, db.WebShellConnectionInput{
		CompanyID: companyID,
		AssetID:   assetID,
		Transport: "direct",
		Name:      fmt.Sprintf("ws-%d", suffix),
		URL:       fmt.Sprintf("http://%s:%d/shell.php", host, port),
		ShellType: "php",
		Secret:    json.RawMessage(`{"password":"secret"}`),
		Encoding:  "utf-8",
		TargetOS:  "auto",
	}, "tester", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM postex_actions WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM postex_sessions WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE tool_name LIKE 'access_%' AND task_id=$1`, fmt.Sprint(task.ID))
		_, _ = d.Exec(`DELETE FROM audit_events WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM webshell_connections WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM assets WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	fake := &fakeTransport{probe: ProbeResult{TargetOS: "linux", Encoding: "utf-8", Banner: "ok", Bytes: 2}}
	svc := NewService(d, intercept.New(d))
	svc.WebShell = fake
	svc.TargetGate = func(context.Context, string, string) intercept.TargetResult {
		return intercept.TargetResult{}
	}
	svc.Dial = (&net.Dialer{}).DialContext

	out, err := svc.Probe(ctx, conn.ID, task.ID, "tester", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Session.Kind != "webshell" || out.Session.AttributionStatus != "confirmed" {
		t.Fatalf("session = %+v", out.Session)
	}

	key := fmt.Sprintf("key-%d", suffix)
	action, err := svc.Exec(ctx, ExecRequest{
		SessionID: out.Session.ID, TaskID: task.ID, Command: "whoami",
		ActorID: "tester", IdempotencyKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if action.Status != "queued" || action.RiskTier != "L1" || action.NetworkPath != "direct" {
		t.Fatalf("action = %+v", action)
	}
	if _, err := d.Exec(`UPDATE postex_sessions SET origin_task_id=NULL WHERE id=$1`, out.Session.ID); err != nil {
		t.Fatal(err)
	}
	taskSessions, err := d.ListPostexSessions(ctx, db.PostexSessionFilter{TaskID: task.ID, IncludeC2: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(taskSessions) != 1 || taskSessions[0].ID != out.Session.ID {
		t.Fatalf("task sessions = %+v, want session %d via postex_actions.task_id", taskSessions, out.Session.ID)
	}
	again, err := svc.Exec(ctx, ExecRequest{
		SessionID: out.Session.ID, TaskID: task.ID, Command: "whoami",
		ActorID: "tester", IdempotencyKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != action.ID {
		t.Fatalf("idempotent replay created action %d, want %d", again.ID, action.ID)
	}
	var activityCount int
	if err := d.QueryRow(`
SELECT count(*) FROM activity
WHERE exploration_id=$1 AND kind='access_action' AND metadata->>'action_id'=$2`,
		task.ExplorationID, fmt.Sprint(action.ID)).Scan(&activityCount); err != nil {
		t.Fatal(err)
	}
	if activityCount != 1 {
		t.Fatalf("access activity rows = %d, want 1", activityCount)
	}
	if _, err := svc.Exec(ctx, ExecRequest{
		SessionID: out.Session.ID, TaskID: task.ID, Command: "id",
		ActorID: "tester", IdempotencyKey: key,
	}); !errors.Is(err, db.ErrPostexActionConflict) {
		t.Fatalf("reused key with another command: %v, want conflict", err)
	}
	if err := NewDispatcher(svc).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	done, err := d.GetPostexAction(ctx, action.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != "success" || done.OutputPreview != "ok" || fake.last != "whoami" {
		t.Fatalf("dispatched action = %+v last=%q", done, fake.last)
	}

	riskAction, err := svc.Exec(ctx, ExecRequest{
		SessionID: out.Session.ID, TaskID: task.ID, Command: "cat /etc/passwd",
		ActorID: "tester", IdempotencyKey: key + "-risk",
	})
	if err != nil {
		t.Fatal(err)
	}
	if riskAction.Status != "awaiting_approval" || riskAction.ApprovalID == nil {
		t.Fatalf("L3+ action = %+v, want awaiting approval", riskAction)
	}
	if err := d.DecideInterceptPending(*riskAction.ApprovalID, "allowed"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReconcilePostexApprovals(ctx); err != nil {
		t.Fatal(err)
	}
	approved, err := d.GetPostexAction(ctx, riskAction.ID)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != "queued" {
		t.Fatalf("approved action = %s, want queued", approved.Status)
	}

	if err := NewDispatcher(svc).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	riskDone, err := d.GetPostexAction(ctx, riskAction.ID)
	if err != nil {
		t.Fatal(err)
	}
	if riskDone.Status != "success" || riskDone.OutputPreview != "ok" || fake.last != "cat /etc/passwd" {
		t.Fatalf("dispatched risk action = %+v last=%q", riskDone, fake.last)
	}
}

func boolPtr(v bool) *bool { return &v }
