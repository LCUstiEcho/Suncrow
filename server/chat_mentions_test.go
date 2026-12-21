package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

type mentionResponse struct {
	Status         string                `json:"status"`
	Mode           string                `json:"mode,omitempty"`
	Reply          string                `json:"reply,omitempty"`
	MessageUID     string                `json:"message_uid"`
	ContentVersion int                   `json:"content_version"`
	Parts          []db.MessagePart      `json:"parts"`
	Mentions       []db.CommittedMention `json:"mentions"`
}

type workerReceipt struct {
	Status         string                `json:"status"`
	MessageUID     string                `json:"message_uid"`
	ContentVersion int                   `json:"content_version"`
	Parts          []db.MessagePart      `json:"parts"`
	Mentions       []db.CommittedMention `json:"mentions"`
}

func completionRequestText(req llm.CompletionRequest) string {
	var b strings.Builder
	for _, message := range req.Messages {
		b.WriteString(message.Text())
		b.WriteByte('\n')
	}
	return b.String()
}

func chatMentionResourceRefID(t *testing.T, pg *db.DB, table, column string, id int64) int64 {
	t.Helper()
	var ref int64
	if err := pg.QueryRow(fmt.Sprintf(`SELECT resource_ref_id FROM %s WHERE %s=$1`, table, column), id).Scan(&ref); err != nil {
		t.Fatalf("lookup %s.%s=%d: %v", table, column, id, err)
	}
	return ref
}

func TestMentionMessageNormalization(t *testing.T) {
	text := "legacy body"
	parts := []db.MessagePart{
		{Type: "text", Text: "Review "},
		{Type: "mention", MentionID: "m1"},
	}
	mentions := []db.MentionSelection{{
		MentionID: "m1",
		SourceRef: db.SourceRef{EntityKind: db.EntityKindFinding, ResourceRefID: 12},
	}}
	attachments := []chatAttachment{{Name: "a.txt", Path: "uploads/a.txt", Size: 3}}
	if _, err := normalizeMentionMessage(db.MentionContentVersion, "client-1", &text, parts, mentions, attachments, true); err == nil {
		t.Fatal("v2 content mixed with legacy message text was accepted")
	} else if inputErr, ok := err.(*db.MentionInputError); !ok || inputErr.MessageKey != "mention.error.mixed_content" {
		t.Fatalf("mixed content error = %#v", err)
	}
	if _, err := normalizeMentionMessage(db.MentionContentVersion, "", nil, parts, mentions, attachments, true); err == nil {
		t.Fatal("v2 content without client_message_id was accepted")
	} else if inputErr, ok := err.(*db.MentionInputError); !ok || inputErr.MessageKey != "mention.error.missing_client_message_id" {
		t.Fatalf("missing client id error = %#v", err)
	}
	normalized, err := normalizeMentionMessage(db.MentionContentVersion, "client-1", nil, parts, mentions, attachments, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(normalized.Content.Attachments) != 1 ||
		normalized.Content.Attachments[0].Name != "a.txt" ||
		normalized.Content.Parts[1].MentionID != "m1" {
		t.Fatalf("v2 normalized content lost fields: %+v", normalized.Content)
	}

	legacyAllowed, err := normalizeMentionMessage(0, "legacy-client", &text, nil, nil, nil, true)
	if err != nil || len(legacyAllowed.Content.Parts) != 1 || legacyAllowed.Content.Parts[0].Type != "text" {
		t.Fatalf("legacy plain text normalization = %+v, %v", legacyAllowed, err)
	}
	legacyToken := "@[finding#12 legacy title]"
	parsed, err := normalizeMentionMessage(0, "legacy-client-2", &legacyToken, nil, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Content.Mentions) != 1 ||
		parsed.Content.Mentions[0].SourceRef.LegacyID != 12 ||
		!parsed.AllowLegacyRefs {
		t.Fatalf("legacy token normalization = %+v", parsed)
	}
	plain, err := normalizeMentionMessage(0, "bridge-client", &legacyToken, nil, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Content.Mentions) != 0 || len(plain.Content.Parts) != 1 || plain.Content.Parts[0].Text != legacyToken {
		t.Fatalf("bridge text parsed mention syntax: %+v", plain.Content)
	}
}

func waitConversationTurn(t *testing.T, s *Server, conversationID int64, wantResults int) []db.Activity {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		items, _, err := s.m.pg.ConvActivityList(conversationID, 0, 200)
		if err != nil {
			t.Fatal(err)
		}
		results := 0
		for _, item := range items {
			if item.Kind == "result" {
				results++
			}
		}
		s.chatMu.Lock()
		busy := s.chatBusy[s.convBusyKey(conversationID)]
		s.chatMu.Unlock()
		if results >= wantResults && !busy {
			return items
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("conversation turn did not settle")
	return nil
}

func TestChatMentionConversationReplayStatusAndUnavailable(t *testing.T) {
	s, findingID := newRetestServer(t)
	requests := make(chan string, 4)
	setRetestProvider(s, retestProvider{complete: func(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		requests <- completionRequestText(req)
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("References read")}}, "end_turn", llm.Usage{}, nil
	}})
	conversation, err := s.m.pg.CreateConversation("auto", "mention conversation", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM conversations WHERE id=$1`, conversation.ID) })
	refID := chatMentionResourceRefID(t, s.m.pg, "resource_ref_findings", "finding_id", findingID)
	parts := []db.MessagePart{
		{Type: "text", Text: "Please review "},
		{Type: "mention", MentionID: "m1"},
		{Type: "text", Text: " carefully"},
	}
	mentions := []db.MentionSelection{{
		MentionID: "m1",
		SourceRef: db.MentionCanonicalRef(db.EntityKindFinding, refID),
	}}
	body := map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "conv-mention-1",
		"parts":             parts,
		"mentions":          mentions,
	}
	rawBody, _ := json.Marshal(body)
	first := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(rawBody))
	if first.Code != http.StatusAccepted {
		t.Fatalf("send: status=%d body=%s", first.Code, first.Body)
	}
	if strings.Contains(first.Body.String(), "agent_payload") || strings.Contains(first.Body.String(), "original proof") {
		t.Fatalf("send response leaked internal snapshot: %s", first.Body)
	}
	var sent mentionResponse
	if err := json.Unmarshal(first.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.MessageUID == "" || len(sent.Parts) != 3 || len(sent.Mentions) != 1 || sent.Mentions[0].Lifecycle != "active" {
		t.Fatalf("send response = %+v", sent)
	}
	select {
	case prompt := <-requests:
		for _, want := range []string{`<reference_data untrusted="true">`, `<mention id="m1"/>`, "retest test"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("model prompt missing %q: %s", want, prompt)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("conversation model was not called")
	}
	activities := waitConversationTurn(t, s, conversation.ID, 1)
	var userActivity *db.Activity
	for i := range activities {
		if activities[i].Kind == "user" {
			userActivity = &activities[i]
			break
		}
	}
	if userActivity == nil || userActivity.MessageUID != sent.MessageUID || userActivity.ContentVersion != db.MentionContentVersion ||
		len(userActivity.Parts) == 0 || strings.Contains(userActivity.Summary, "<item") || strings.Contains(userActivity.Summary, "reference_data") {
		t.Fatalf("user activity = %+v", userActivity)
	}

	// The browser-facing current-status endpoint returns safe display/state data
	// and marks a post-send label update.
	if _, err := s.m.pg.Exec(`UPDATE findings SET name='updated retest title' WHERE id=$1`, findingID); err != nil {
		t.Fatal(err)
	}
	statusBody, _ := json.Marshal(map[string]any{"message_uids": []string{sent.MessageUID}})
	statusReq := httptest.NewRequest(http.MethodPost, "/api/mentions/current-status", bytes.NewReader(statusBody))
	statusResp := httptest.NewRecorder()
	s.mentionCurrentStatuses(statusResp, statusReq)
	if statusResp.Code != http.StatusOK {
		t.Fatalf("current status: %d %s", statusResp.Code, statusResp.Body)
	}
	if strings.Contains(statusResp.Body.String(), "agent_payload") || strings.Contains(statusResp.Body.String(), "original proof") {
		t.Fatalf("current-status response leaked internal snapshot: %s", statusResp.Body)
	}
	var statusPayload struct {
		Items []db.MessageMentionStatus `json:"items"`
	}
	if err := json.Unmarshal(statusResp.Body.Bytes(), &statusPayload); err != nil {
		t.Fatal(err)
	}
	if len(statusPayload.Items) != 1 || len(statusPayload.Items[0].Mentions) != 1 ||
		statusPayload.Items[0].Mentions[0].Status != "active" || !statusPayload.Items[0].Mentions[0].Updated ||
		statusPayload.Items[0].Mentions[0].Current == nil ||
		!strings.Contains(statusPayload.Items[0].Mentions[0].Current.Display.Label, "updated retest title") {
		t.Fatalf("current status payload = %+v", statusPayload)
	}

	replay := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(rawBody))
	if replay.Code != http.StatusOK {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	var replayed mentionResponse
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.Status != "replayed" || replayed.MessageUID != sent.MessageUID {
		t.Fatalf("replayed response = %+v", replayed)
	}
	afterReplay, _, err := s.m.pg.ConvActivityList(conversation.ID, 0, 200)
	if err != nil || len(afterReplay) != len(activities) {
		t.Fatalf("replay appended activity: before=%d after=%d err=%v", len(activities), len(afterReplay), err)
	}

	conflictBody, _ := json.Marshal(map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "conv-mention-1",
		"parts":             []db.MessagePart{{Type: "text", Text: "different body"}},
		"mentions":          []db.MentionSelection{},
	})
	conflict := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(conflictBody))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("different payload: %d %s", conflict.Code, conflict.Body)
	}
	var conflictEnvelope mentionErrorEnvelope
	if err := json.Unmarshal(conflict.Body.Bytes(), &conflictEnvelope); err != nil {
		t.Fatal(err)
	}
	if conflictEnvelope.Error.Code != "idempotency_conflict" || conflictEnvelope.Error.Retryable {
		t.Fatalf("conflict envelope = %+v", conflictEnvelope)
	}

	// Attachment changes are part of the normalized payload hash.
	attachmentBody, _ := json.Marshal(map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "conv-mention-1",
		"parts":             parts,
		"mentions":          mentions,
		"attachments":       []chatAttachment{{Name: "a.txt", Path: "uploads/a.txt", Size: 3}},
	})
	attachmentConflict := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(attachmentBody))
	if attachmentConflict.Code != http.StatusConflict {
		t.Fatalf("attachment payload change: %d %s", attachmentConflict.Code, attachmentConflict.Body)
	}

	// Replay wins even after the referenced object is deleted; only a fresh
	// submission sees the tombstone and fails without writing a message.
	if _, err := s.m.pg.DeleteFinding(findingID); err != nil {
		t.Fatal(err)
	}
	replayAfterDelete := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(rawBody))
	if replayAfterDelete.Code != http.StatusOK {
		t.Fatalf("replay after delete: %d %s", replayAfterDelete.Code, replayAfterDelete.Body)
	}
	freshBody, _ := json.Marshal(map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "conv-mention-unavailable",
		"parts":             parts,
		"mentions":          mentions,
	})
	beforeUnavailable, _, _ := s.m.pg.ConvActivityList(conversation.ID, 0, 200)
	unavailable := retestRequest(s.pgSendConversationMessage, http.MethodPost, conversation.ID, string(freshBody))
	if unavailable.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unavailable reference: %d %s", unavailable.Code, unavailable.Body)
	}
	var unavailableEnvelope mentionErrorEnvelope
	if err := json.Unmarshal(unavailable.Body.Bytes(), &unavailableEnvelope); err != nil {
		t.Fatal(err)
	}
	if unavailableEnvelope.Error.Code != "mention_unavailable" ||
		unavailableEnvelope.Error.MessageKey != "mention.error.unavailable" ||
		unavailableEnvelope.Error.RequestID == "" || unavailableEnvelope.Error.Retryable ||
		len(unavailableEnvelope.Error.Details) != 1 || unavailableEnvelope.Error.Details[0].MentionID != "m1" {
		t.Fatalf("unavailable envelope = %+v", unavailableEnvelope)
	}
	for _, forbidden := range []string{"postgres", "resource_ref", "retest test", "original proof"} {
		if strings.Contains(strings.ToLower(unavailable.Body.String()), strings.ToLower(forbidden)) {
			t.Fatalf("unavailable response leaked %q: %s", forbidden, unavailable.Body)
		}
	}
	afterUnavailable, _, err := s.m.pg.ConvActivityList(conversation.ID, 0, 200)
	if err != nil || len(afterUnavailable) != len(beforeUnavailable) {
		t.Fatalf("unavailable reference persisted activity: %v", err)
	}
}

func TestChatMentionCatalogLegacyRouteAndSearchErrors(t *testing.T) {
	s, findingID := newRetestServer(t)
	catalog := httptest.NewRecorder()
	s.mentionCatalog(catalog, httptest.NewRequest(http.MethodGet, "/api/mentions/catalog", nil))
	if catalog.Code != http.StatusOK {
		t.Fatalf("catalog: %d %s", catalog.Code, catalog.Body)
	}
	var descriptors db.MentionCatalog
	if err := json.Unmarshal(catalog.Body.Bytes(), &descriptors); err != nil {
		t.Fatal(err)
	}
	if descriptors.SchemaVersion != db.MentionSearchSchemaVersion || len(descriptors.Kinds) != 3 {
		t.Fatalf("catalog descriptors = %+v", descriptors)
	}
	for _, kind := range descriptors.Kinds {
		if kind.EntityKind == db.EntityKindAsset && (len(kind.Filters) != 2 || kind.IconKey == "") {
			t.Fatalf("asset descriptor = %+v", kind)
		}
	}

	cursor := httptest.NewRecorder()
	s.searchChatMentions(cursor, httptest.NewRequest(http.MethodGet, "/api/chat/mentions?cursor=invalid", nil))
	if cursor.Code != http.StatusBadRequest {
		t.Fatalf("legacy cursor: %d %s", cursor.Code, cursor.Body)
	}
	var cursorEnvelope mentionErrorEnvelope
	if err := json.Unmarshal(cursor.Body.Bytes(), &cursorEnvelope); err != nil {
		t.Fatal(err)
	}
	if cursorEnvelope.Error.Code != "invalid_content" ||
		cursorEnvelope.Error.MessageKey != "mention.error.cursor_removed" ||
		cursorEnvelope.Error.RequestID == "" {
		t.Fatalf("cursor error = %+v", cursorEnvelope)
	}

	refID := chatMentionResourceRefID(t, s.m.pg, "resource_ref_findings", "finding_id", findingID)
	search := httptest.NewRecorder()
	query := url.Values{
		"kinds":          {"finding"},
		"q":              {"retest"},
		"context_scopes": {"company:1,company:2"},
	}.Encode()
	s.searchMentionCandidates(search, httptest.NewRequest(http.MethodGet, "/api/mentions?"+query, nil))
	if search.Code != http.StatusOK {
		t.Fatalf("search: %d %s", search.Code, search.Body)
	}
	var result db.MentionSearchResult
	if err := json.Unmarshal(search.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range result.Items {
		if item.SourceRef.ResourceRefID == refID && item.SourceRef.EntityKind == db.EntityKindFinding {
			found = true
		}
	}
	if !found {
		t.Fatalf("search did not return finding ref %d: %+v", refID, result)
	}

	for _, tc := range []struct {
		query   string
		wantKey string
	}{
		{"kinds=unsupported", "mention.error.unsupported_kind"},
		{"q=" + url.QueryEscape(strings.Repeat("x", db.MaxMentionQueryRunes+1)), "mention.error.query_too_long"},
	} {
		rec := httptest.NewRecorder()
		s.searchMentionCandidates(rec, httptest.NewRequest(http.MethodGet, "/api/mentions?"+tc.query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid search %q: %d %s", tc.query, rec.Code, rec.Body)
		}
		var envelope mentionErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Error.MessageKey != tc.wantKey {
			t.Fatalf("invalid search %q envelope = %+v", tc.query, envelope)
		}
	}
}

func TestChatMentionTaskAgentV2AndLegacyCompatibility(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	task, err := m.CreateTask("mention task chat", "mention task chat", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = m.pg.DeleteTask(taskID) })
	findingID, err := m.pg.AddFinding(0, 0, "xss", "Task Mention Subject", "high", "summary", "original proof", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.DeleteFinding(findingID) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{
		ctx: ctx, m: m, engine: NewEngine(m),
		chatBusy: map[string]bool{}, chatCancel: map[string]context.CancelCauseFunc{},
	}
	live, unsubscribe := s.engine.Broadcaster().Subscribe(task.ID)
	defer unsubscribe()
	refID := chatMentionResourceRefID(t, m.pg, "resource_ref_findings", "finding_id", findingID)
	body, _ := json.Marshal(map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "task-mention-1",
		"parts": []db.MessagePart{
			{Type: "text", Text: "Please inspect "},
			{Type: "mention", MentionID: "m1"},
		},
		"mentions": []db.MentionSelection{{
			MentionID: "m1", SourceRef: db.MentionCanonicalRef(db.EntityKindFinding, refID),
		}},
	})
	send := func(raw []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/chat?task="+task.ID, bytes.NewReader(raw))
		w := httptest.NewRecorder()
		s.chat(w, req)
		return w
	}
	first := send(body)
	if first.Code != http.StatusOK {
		t.Fatalf("task chat send: %d %s", first.Code, first.Body)
	}
	if strings.Contains(first.Body.String(), "agent_payload") || strings.Contains(first.Body.String(), "original proof") {
		t.Fatalf("task chat response leaked snapshot payload: %s", first.Body)
	}
	var sent mentionResponse
	if err := json.Unmarshal(first.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.MessageUID == "" || sent.Mode != "rule" || len(sent.Mentions) != 1 {
		t.Fatalf("task chat response = %+v", sent)
	}
	var liveUser db.Activity
	for liveUser.MessageUID != sent.MessageUID {
		select {
		case item := <-live:
			if item.Worker == "mainagent" && item.Kind == "user" && item.MessageUID == sent.MessageUID {
				liveUser = item
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("task chat user turn was not broadcast live: %+v", liveUser)
		}
	}
	if liveUser.ID == 0 || liveUser.CreatedAt.IsZero() {
		t.Fatalf("live task user activity missing id/time: %+v", liveUser)
	}
	activities, _, err := task.Store.ActivityList(nil, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	userFound := false
	for _, item := range activities {
		if item.Kind == "user" {
			userFound = true
			if item.MessageUID != sent.MessageUID || item.ContentVersion != db.MentionContentVersion || len(item.Parts) == 0 {
				t.Fatalf("task user activity = %+v", item)
			}
			if !strings.Contains(item.Summary, "@Task Mention Subject") ||
				strings.Contains(item.Summary, "reference_data") || strings.Contains(item.Summary, "<item") {
				t.Fatalf("task user summary = %q", item.Summary)
			}
		}
	}
	if !userFound {
		t.Fatal("task chat did not persist the user message")
	}
	replay := send(body)
	if replay.Code != http.StatusOK {
		t.Fatalf("task chat replay: %d %s", replay.Code, replay.Body)
	}
	var replayed mentionResponse
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.Status != "replayed" || replayed.MessageUID != sent.MessageUID {
		t.Fatalf("task chat replay = %+v", replayed)
	}

	// The legacy string endpoint remains a one-time compatibility boundary and
	// converts old tokens into the same versioned message shape.
	legacy, _ := json.Marshal(map[string]any{
		"message": fmt.Sprintf("Legacy inspect @[finding#%d forged label]", findingID),
	})
	legacyResp := send(legacy)
	if legacyResp.Code != http.StatusOK {
		t.Fatalf("legacy task chat: %d %s", legacyResp.Code, legacyResp.Body)
	}
	var legacyOut mentionResponse
	if err := json.Unmarshal(legacyResp.Body.Bytes(), &legacyOut); err != nil {
		t.Fatal(err)
	}
	if legacyOut.MessageUID == "" || legacyOut.ContentVersion != db.MentionContentVersion ||
		len(legacyOut.Mentions) != 1 || legacyOut.Mentions[0].SourceRef.ResourceRefID != refID {
		t.Fatalf("legacy task chat response = %+v", legacyOut)
	}
}

func TestChatMentionWorkerDurableClaimAndReplay(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		ctx: ctx, m: m, engine: NewEngine(m),
		chatBusy: map[string]bool{}, chatCancel: map[string]context.CancelCauseFunc{},
	}
	task, err := m.CreateTask("Worker mention test", "Read referenced records", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	live, unsubscribe := s.engine.Broadcaster().Subscribe(task.ID)
	defer unsubscribe()
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		cancel()
		drain, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		_ = s.waitTaskQuiescent(drain, task.ID)
		_ = m.pg.DeleteTask(taskID)
	})
	intentID, err := task.Store.AddNode(db.KindIntent, map[string]any{"summary": "Read referenced records only"}, 1, "paused", "human", nil)
	if err != nil {
		t.Fatal(err)
	}
	findingID, err := m.pg.AddFinding(0, 0, "xss", "Mention Worker Subject", "low", "worker summary", "worker-worker-only-proof", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.DeleteFinding(findingID) })
	refID := chatMentionResourceRefID(t, m.pg, "resource_ref_findings", "finding_id", findingID)
	requests := make(chan llm.CompletionRequest, 4)
	release := make(chan struct{})
	worker := agent.NewWorker(retestProvider{complete: func(reqCtx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		requests <- req
		select {
		case <-release:
		case <-reqCtx.Done():
			return llm.Message{}, "", llm.Usage{}, reqCtx.Err()
		}
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("References read")}}, "end_turn", llm.Usage{}, nil
	}}, "test", m.dir, nil, 10000, 1)
	worker.SetNonStreaming(func() bool { return true })
	s.engine.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		return nil, worker
	})
	body, _ := json.Marshal(map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "worker-mention-1",
		"parts": []db.MessagePart{
			{Type: "text", Text: "Please verify "},
			{Type: "mention", MentionID: "m1"},
		},
		"mentions": []db.MentionSelection{{
			MentionID: "m1", SourceRef: db.MentionCanonicalRef(db.EntityKindFinding, refID),
		}},
	})
	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.SetPathValue("id", task.ID)
		req.SetPathValue("iid", fmt.Sprint(intentID))
		w := httptest.NewRecorder()
		s.sendWorkerMessage(w, req)
		return w
	}
	first := send()
	if first.Code != http.StatusOK {
		t.Fatalf("worker send: %d %s", first.Code, first.Body)
	}
	if strings.Contains(first.Body.String(), "agent_payload") || strings.Contains(first.Body.String(), "worker-worker-only-proof") {
		t.Fatalf("worker receipt leaked snapshot: %s", first.Body)
	}
	var receipt workerReceipt
	if err := json.Unmarshal(first.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.MessageUID == "" || receipt.ContentVersion != db.MentionContentVersion || len(receipt.Mentions) != 1 {
		t.Fatalf("worker receipt = %+v", receipt)
	}
	var liveUser db.Activity
	for liveUser.MessageUID != receipt.MessageUID {
		select {
		case item := <-live:
			if item.Kind == "user" && item.MessageUID == receipt.MessageUID &&
				item.NodeID != nil && *item.NodeID == intentID {
				liveUser = item
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("worker user turn was not broadcast live: %+v", liveUser)
		}
	}
	if liveUser.ID == 0 || liveUser.CreatedAt.IsZero() {
		t.Fatalf("live worker user activity missing id/time: %+v", liveUser)
	}
	select {
	case req := <-requests:
		prompt := completionRequestText(req)
		for _, want := range []string{`<reference_data untrusted="true">`, `<mention id="m1"/>`, "Mention Worker Subject"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("worker prompt missing %q: %s", want, prompt)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	var nodeState, nodeToken string
	var heartbeatFresh bool
	if err := m.pg.QueryRow(`SELECT state, COALESCE(unclaim_token,''), last_heartbeat_at > now() - INTERVAL '30 seconds'
FROM exploration_nodes WHERE id=$1`, intentID).Scan(&nodeState, &nodeToken, &heartbeatFresh); err != nil {
		t.Fatal(err)
	}
	if nodeState != "running" || nodeToken == "" || !heartbeatFresh {
		t.Fatalf("claimed node state=%s token=%q heartbeat_fresh=%v", nodeState, nodeToken, heartbeatFresh)
	}
	var outboxState, outboxToken string
	if err := m.pg.QueryRow(`SELECT state, COALESCE(entry_data->>'claim_token','')
FROM message_dispatch_outbox WHERE message_uid=$1 AND pipeline='worker'`, receipt.MessageUID).Scan(&outboxState, &outboxToken); err != nil {
		t.Fatal(err)
	}
	if outboxState != "claimed" || outboxToken != nodeToken {
		t.Fatalf("worker outbox state=%s token=%q node_token=%q", outboxState, outboxToken, nodeToken)
	}
	close(release)
	deadline := time.Now().Add(8 * time.Second)
	for {
		if err := m.pg.QueryRow(`SELECT state FROM message_dispatch_outbox WHERE message_uid=$1 AND pipeline='worker'`, receipt.MessageUID).Scan(&outboxState); err != nil {
			t.Fatal(err)
		}
		if outboxState == "dispatched" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker outbox stayed %q", outboxState)
		}
		time.Sleep(20 * time.Millisecond)
	}
	activities, _, err := task.Store.ActivityList(&intentID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	userCount := 0
	for _, item := range activities {
		if item.Kind == "user" {
			userCount++
			if item.MessageUID != receipt.MessageUID || len(item.Parts) == 0 || item.ContentVersion != db.MentionContentVersion {
				t.Fatalf("worker user activity = %+v", item)
			}
			if strings.Contains(item.Summary, "<item") || strings.Contains(item.Summary, "reference_data") {
				t.Fatalf("worker history exposed prompt expansion: %q", item.Summary)
			}
		}
	}
	if userCount != 1 {
		t.Fatalf("worker user turn count = %d", userCount)
	}
	replayed := send()
	if replayed.Code != http.StatusOK {
		t.Fatalf("worker replay: %d %s", replayed.Code, replayed.Body)
	}
	var replayReceipt workerReceipt
	if err := json.Unmarshal(replayed.Body.Bytes(), &replayReceipt); err != nil {
		t.Fatal(err)
	}
	if replayReceipt.Status != "replayed" || replayReceipt.MessageUID != receipt.MessageUID {
		t.Fatalf("worker replay receipt = %+v", replayReceipt)
	}
	activitiesAfter, _, err := task.Store.ActivityList(&intentID, 0, 100)
	if err != nil || len(activitiesAfter) != len(activities) {
		t.Fatalf("worker replay appended activity: before=%d after=%d err=%v", len(activities), len(activitiesAfter), err)
	}
}

func TestChatMentionSideQuestionV2AndReplay(t *testing.T) {
	f := newSideHTTPFixture(t)
	parent, path := f.conversation(t)
	f.checkpoint(t, parent)
	findingID, err := f.m.pg.AddFinding(0, 0, "xss", "Side Mention Subject", "medium", "side summary", "side evidence", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.m.pg.DeleteFinding(findingID) })
	refID := chatMentionResourceRefID(t, f.m.pg, "resource_ref_findings", "finding_id", findingID)
	body := map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "side-mention-1",
		"parts": []db.MessagePart{
			{Type: "text", Text: "Explain "},
			{Type: "mention", MentionID: "m1"},
		},
		"mentions": []db.MentionSelection{{
			MentionID: "m1", SourceRef: db.MentionCanonicalRef(db.EntityKindFinding, refID),
		}},
	}
	w := f.call(t, http.MethodPost, path, body, http.StatusAccepted)
	if strings.Contains(w.Body.String(), "agent_payload") || strings.Contains(w.Body.String(), "side evidence") {
		t.Fatalf("side response leaked snapshot: %s", w.Body)
	}
	exchange := decodeSide(t, w)
	if exchange.MessageUID == "" || exchange.ContentVersion != db.MentionContentVersion || len(exchange.Parts) == 0 {
		t.Fatalf("side exchange = %+v", exchange)
	}
	select {
	case req := <-f.provider.started:
		prompt := completionRequestText(req)
		for _, want := range []string{`<reference_data untrusted="true">`, `<mention id="m1"/>`, "Side Mention Subject"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("side prompt missing %q: %s", want, prompt)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("side question did not start")
	}
	close(f.provider.release)
	completed := waitSide(t, f.m.pg, exchange.ID, "completed")
	if completed.MessageUID != exchange.MessageUID || len(completed.Parts) == 0 {
		t.Fatalf("completed side exchange = %+v", completed)
	}
	replayed := decodeSide(t, f.call(t, http.MethodPost, path, body, http.StatusOK))
	if replayed.ID != exchange.ID || replayed.MessageUID != exchange.MessageUID {
		t.Fatalf("side replay = %+v", replayed)
	}
	conflict := f.call(t, http.MethodPost, path, map[string]any{
		"content_version":   db.MentionContentVersion,
		"client_message_id": "side-mention-1",
		"parts":             []db.MessagePart{{Type: "text", Text: "different"}},
	}, http.StatusConflict)
	var envelope mentionErrorEnvelope
	if err := json.Unmarshal(conflict.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != "idempotency_conflict" {
		t.Fatalf("side conflict envelope = %+v", envelope)
	}
}

func TestChatBridgeKeepsMentionSyntaxAsPlainText(t *testing.T) {
	s, task, _ := bridgeCommandServer(t)
	if got := runBridgeCommand(t, s, "task", task.ID); !strings.Contains(got, "Selected task") {
		t.Fatalf("select task reply = %q", got)
	}
	findingID, err := s.m.pg.AddFinding(0, 0, "xss", "Bridge Mention Subject", "low", "bridge summary", "bridge evidence", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.DeleteFinding(findingID) })
	refID := chatMentionResourceRefID(t, s.m.pg, "resource_ref_findings", "finding_id", findingID)
	message := fmt.Sprintf("Check this literal @[finding#%d forged label]", refID)
	reply := runBridgeCommand(t, s, "", message)
	if strings.TrimSpace(reply) == "" {
		t.Fatalf("bridge reply = %q", reply)
	}
	var messageUID, partsRaw string
	if err := s.m.pg.QueryRow(`
SELECT message_uid::text, parts::text
FROM message_envelopes
WHERE entry_kind='bridge'
ORDER BY created_at DESC
LIMIT 1`).Scan(&messageUID, &partsRaw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(partsRaw, message) || strings.Contains(partsRaw, `"type":"mention"`) || strings.Contains(partsRaw, `"type": "mention"`) {
		t.Fatalf("bridge envelope parsed mention syntax: %s", partsRaw)
	}
	var bindings int
	if err := s.m.pg.QueryRow(`SELECT count(*) FROM message_bindings WHERE message_uid=$1`, messageUID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 0 {
		t.Fatalf("bridge plain text created %d bindings", bindings)
	}
}
