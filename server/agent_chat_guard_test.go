package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkflowOnlyAgentsCannotStartManualConversation(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}

	post := func(agentKey string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"agent_key": agentKey, "title": "guard"})
		req := httptest.NewRequest(http.MethodPost, "/api/conversations", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Workflow-only and task-role agents are not chat assistants.
	for _, key := range []string{"reporter", "retester", "goals", "planner", "mainagent", "worker"} {
		if a, _ := m.pg.GetAgentByKey(key); a == nil {
			t.Fatalf("fixture missing agent %q", key)
		}
		if rec := post(key); rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/conversations with %s = %d body=%s, want 400", key, rec.Code, rec.Body.String())
		}
	}

	// Conversational built-in and user-created custom agents stay available.
	if rec := post("auto"); rec.Code != http.StatusOK {
		t.Fatalf("auto conversation rejected: %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := m.pg.CreateAgent("custom_chat_guard", "Custom", "user-made chat agent"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteAgent("custom_chat_guard") })
	if rec := post("custom_chat_guard"); rec.Code != http.StatusOK {
		t.Fatalf("custom agent conversation rejected: %d body=%s", rec.Code, rec.Body.String())
	}
	// A custom Agent marked workflow-only is refused for manual conversations.
	if err := m.pg.SetAgentChatSelectable("custom_chat_guard", false); err != nil {
		t.Fatal(err)
	}
	if rec := post("custom_chat_guard"); rec.Code != http.StatusBadRequest {
		t.Fatalf("workflow-only custom agent conversation = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	a, err := m.pg.GetAgentByKey("custom_chat_guard")
	if err != nil || a == nil {
		t.Fatalf("reload custom agent: %v", err)
	}
	if a.ChatSelectable {
		t.Fatal("chat_selectable=false was not persisted")
	}
	if dto := agentDTO(a); dto.ChatSelectable {
		t.Fatal("DTO chat_selectable must mirror the manual-conversation guard")
	}
	if err := m.pg.SetAgentChatSelectable("custom_chat_guard", true); err != nil {
		t.Fatal(err)
	}
	if rec := post("custom_chat_guard"); rec.Code != http.StatusOK {
		t.Fatalf("custom agent after re-enabling manual chat = %d body=%s", rec.Code, rec.Body.String())
	}
}
