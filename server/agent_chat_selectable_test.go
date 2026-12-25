package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgentChatSelectableConfigPatch(t *testing.T) {
	pg := openToolsPG(t)
	key := "chat_selectable_test_agent"
	_ = pg.DeleteAgent(key)
	a, err := pg.CreateAgent(key, "Chat selectable test", "temporary test agent")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteAgent(a.Key) })

	s := &Server{m: &Manager{pg: pg}}
	call := func(agentKey, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/agents/"+agentKey+"/config", strings.NewReader(body))
		req.SetPathValue("key", agentKey)
		rr := httptest.NewRecorder()
		s.pgSaveAgentConfig(rr, req)
		return rr
	}

	if rr := call(a.Key, `{"chat_selectable":false}`); rr.Code != 200 {
		t.Fatalf("disable manual chat status=%d body=%s", rr.Code, rr.Body.String())
	}
	got, err := pg.GetAgentByKey(a.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ChatSelectable {
		t.Fatalf("chat_selectable = %v, want false", got != nil && got.ChatSelectable)
	}
	// A partial patch (no chat_selectable field) must leave the flag untouched.
	if rr := call(a.Key, `{"max_turns":3}`); rr.Code != 200 {
		t.Fatalf("partial patch status=%d body=%s", rr.Code, rr.Body.String())
	}
	if got, _ = pg.GetAgentByKey(a.Key); got == nil || got.ChatSelectable {
		t.Fatal("partial config patch reset chat_selectable")
	}
	if rr := call(a.Key, `{"chat_selectable":true}`); rr.Code != 200 {
		t.Fatalf("re-enable manual chat status=%d body=%s", rr.Code, rr.Body.String())
	}
	if got, _ = pg.GetAgentByKey(a.Key); got == nil || !got.ChatSelectable {
		t.Fatal("chat_selectable was not restored")
	}
	// Built-in roles keep their code-owned rule.
	if rr := call("worker", `{"chat_selectable":false}`); rr.Code != 400 {
		t.Fatalf("builtin chat_selectable patch = %d, want 400", rr.Code)
	}
}
