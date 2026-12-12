package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

func accessToolText(t *testing.T, res actool.Result) string {
	t.Helper()
	for _, block := range res.Content {
		if strings.TrimSpace(block.Text) != "" {
			return block.Text
		}
	}
	t.Fatal("tool result has no text block")
	return ""
}

// The model must never be able to name the task whose scope authorizes an
// Access call. task_id is injected from RunInfo, so no tool schema may
// advertise it.
func TestAccessToolSchemasDoNotExposeTaskID(t *testing.T) {
	s := &Server{}
	for _, tool := range s.accessTools() {
		raw, err := json.Marshal(tool.InputSchema())
		if err != nil {
			t.Fatalf("%s schema: %v", tool.Name(), err)
		}
		if strings.Contains(string(raw), `"task_id"`) {
			t.Errorf("%s exposes task_id in its schema: %s", tool.Name(), raw)
		}
	}
}

// A task_id in the model arguments must be ignored: the run context decides
// which task scope is applied. The returned task_id proves which one won.
func TestAccessToolIgnoresModelTaskID(t *testing.T) {
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })
	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	const contextTaskID int64 = 4242
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: contextTaskID})
	res, err := h.s.toolAccessList().Call(ctx, json.RawMessage(`{"task_id":999999,"limit":1}`),
		&actool.ToolContext{AgentID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("access_list failed: %s", accessToolText(t, res))
	}
	var out struct {
		TaskID int64 `json:"task_id"`
	}
	if err := json.Unmarshal([]byte(accessToolText(t, res)), &out); err != nil {
		t.Fatal(err)
	}
	if out.TaskID != contextTaskID {
		t.Fatalf("task_id = %d, want run-context %d", out.TaskID, contextTaskID)
	}
}

func TestAccessToolHidesC2WhenDisabled(t *testing.T) {
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })
	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("Access Tool C2 Gate %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	var providerID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO c2_providers(name, company_id, endpoint)
VALUES ('tool-gate-sliver',$1,'grpc+tls://127.0.0.1:31337')
RETURNING id`, companyID).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	var sessionID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO postex_sessions
    (kind, session_kind, company_id, c2_provider_id, external_id, status,
     target_host, target_host_source)
VALUES ('c2','beacon',$1,$2,'tool-gate-ext','active',$3,'hostname')
RETURNING id`, companyID, providerID, fmt.Sprintf("gate-%d.example.test", suffix)).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM postex_sessions WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM c2_providers WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 1})
	res, err := h.s.toolAccessGet().Call(ctx,
		json.RawMessage(fmt.Sprintf(`{"postex_session_id":%d}`, sessionID)),
		&actool.ToolContext{AgentID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("access_get exposed a C2 session while c2.enabled=false: %s", accessToolText(t, res))
	}
	if text := accessToolText(t, res); !strings.Contains(text, "C2 is disabled") {
		t.Fatalf("access_get error = %q, want C2 disabled", text)
	}

	res, err = h.s.toolAccessList().Call(ctx, json.RawMessage(`{"kind":"c2"}`),
		&actool.ToolContext{AgentID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(accessToolText(t, res), "C2 is disabled") {
		t.Fatalf("access_list c2 while disabled = %v %q", res.IsError, accessToolText(t, res))
	}
}
