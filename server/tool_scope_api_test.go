package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// GET /api/tools decorates the system-tool catalog with the code-owned scope
// metadata (agent.BuiltinToolScope) so the tools page and the agent editor can
// warn about task-run bindings and flag global-admin / destructive tools.
func TestToolsAPIDecoratesScopeMetadata(t *testing.T) {
	pg := openToolsPG(t)
	s := &Server{m: &Manager{pg: pg}}
	rr := httptest.NewRecorder()
	s.pgListTools(rr, httptest.NewRequest("GET", "/api/tools", nil))
	if rr.Code != 200 {
		t.Fatalf("list tools status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Tools []struct {
			Key         string `json:"key"`
			Scope       string `json:"scope"`
			ScopeNote   string `json:"scope_note"`
			Destructive bool   `json:"destructive"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	byKey := map[string]int{}
	for i, tool := range resp.Tools {
		byKey[tool.Key] = i
	}
	expect := func(key, scope string, destructive bool) {
		t.Helper()
		i, ok := byKey[key]
		if !ok {
			t.Fatalf("seeded tool %s missing from /api/tools", key)
		}
		got := resp.Tools[i]
		if got.Scope != scope {
			t.Errorf("%s scope=%q, want %q", key, got.Scope, scope)
		}
		if got.Destructive != destructive {
			t.Errorf("%s destructive=%v, want %v", key, got.Destructive, destructive)
		}
		if scope != "chat-capable" && got.ScopeNote == "" {
			t.Errorf("%s has no scope_note", key)
		}
	}
	expect("report_finding", "task-run", false)
	expect("access_list", "task-run", false)
	expect("list_assets", "chat-capable", false)
	expect("delete_assets_by_host", "global-admin", true)
	expect("create_mcp", "global-admin", false)
	expect("kill_work", "task-run", true)
}
