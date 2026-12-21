package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const maxWorkerMessageBytes = 64 << 10

func validWorkerMessageRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':' {
			continue
		}
		return false
	}
	return true
}

// sendWorkerMessage continues a paused Worker intent with a human-authored message.
// The message is injected as the next turn's input through the same
// resume-from-transcript path the worker uses on a normal resume (ExecuteWithMessage),
// so this reuses the existing pause/resume machinery rather than a bespoke protocol.
// The run happens in a dedicated goroutine outside the worker pool (runDetachedIntent),
// so the message is picked up immediately even when every pool slot is busy — the same
// way the main-agent chat handler starts its run directly. The message, structured
// mention envelope and dispatch intent are committed atomically; a durable outbox
// row drives delivery, and a process restart recovers the claim from the stored
// intent state instead of dropping the message.
func (s *Server) sendWorkerMessage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	iid, err := strconv.ParseInt(r.PathValue("iid"), 10, 64)
	if err != nil || iid <= 0 {
		writeErr(w, http.StatusBadRequest, "bad intent id")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkerMessageBytes)
	var req struct {
		Message         *string               `json:"message"`
		ContentVersion  int                   `json:"content_version,omitempty"`
		ClientMessageID string                `json:"client_message_id,omitempty"`
		RequestID       string                `json:"request_id,omitempty"`
		Parts           []db.MessagePart      `json:"parts,omitempty"`
		Mentions        []db.MentionSelection `json:"mentions,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "Request body too large")
			return
		}
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	clientID := strings.TrimSpace(req.ClientMessageID)
	requestID := strings.TrimSpace(req.RequestID)
	if req.ContentVersion != db.MentionContentVersion && requestID == "" {
		writeErr(w, http.StatusBadRequest, "request_id must be 1-128 characters of letters, digits, -, _, . or :")
		return
	}
	if clientID == "" {
		clientID = requestID
	} else if requestID != "" && requestID != clientID {
		writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.client_message_id_mismatch"})
		return
	}
	if !validWorkerMessageRequestID(clientID) {
		writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.invalid_client_message_id"})
		return
	}
	normalized, err := normalizeMentionMessage(req.ContentVersion, clientID, req.Message, req.Parts, req.Mentions, nil, true)
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	requestID = normalized.ClientMessageID
	actorID := s.requestActorID(r)
	outboxData := mentionWorkerEntryData{TaskID: t.ID, IntentID: iid, ActorID: actorID}
	submitIn := db.SubmitMessageInput{
		ActorID:         actorID,
		EntryKind:       db.EntryKindWorker,
		ScopeID:         "task:" + t.ID + ":intent:" + strconv.FormatInt(iid, 10),
		ClientMessageID: requestID,
		Content:         normalized.Content,
		AllowLegacyRefs: normalized.AllowLegacyRefs,
		Outbox:          []db.OutboxSpec{{Pipeline: db.PipelineWorker, EntryData: &outboxData}},
	}
	// A committed request replays before task lifecycle, paused-state or
	// resource checks. This is what makes retrying a timed-out send safe.
	existing, err := s.m.pg.LookupCommittedMessage(r.Context(), submitIn)
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	if existing != nil {
		writeWorkerMessageReceipt(w, http.StatusOK, "replayed", iid, requestID, existing)
		return
	}

	// Reject non-runnable task lifecycles up front so the caller gets a clear reason
	// instead of a silent no-op. The intent itself must be paused: the UI flow is
	// interrupt (pause) first, then send.
	if s.engine.IsDeleting(t.ID) {
		writeErr(w, http.StatusConflict, "Task is being deleted; cannot send a message to the Worker")
		return
	}
	lifecycle := t.lifecycleSnapshot()
	switch {
	case lifecycle.Paused || s.engine.IsPaused(t.ID):
		writeErr(w, http.StatusConflict, "Task is paused; resume the task before sending a message to the Worker")
		return
	case lifecycle.Queued:
		writeErr(w, http.StatusConflict, "A queued task cannot receive Worker messages")
		return
	case isTerminalStatus(lifecycle.Status):
		writeErr(w, http.StatusConflict, "A terminal task cannot receive Worker messages")
		return
	case s.engine.isSettling(t.ID):
		writeErr(w, http.StatusConflict, "Task is settling; cannot send a message to the Worker")
		return
	}

	node, err := t.Store.GetNode(iid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if node == nil {
		if inherited, sourceErr := t.Store.GetNodeWithSources(iid); sourceErr == nil && inherited != nil && inherited.Inherited {
			writeErr(w, http.StatusConflict, "Inherited intents are read-only and cannot receive Worker messages")
			return
		}
		writeErr(w, http.StatusNotFound, "intent not found")
		return
	}
	if node.Kind != db.KindIntent {
		writeErr(w, http.StatusConflict, "node is not an intent")
		return
	}
	if node.State != "paused" {
		writeErr(w, http.StatusConflict, "Only a paused Worker accepts messages; pause it first")
		return
	}

	var humanTurn db.Activity
	hook := func(tx *sql.Tx, messageUID string, content db.MessageContent, result *db.CommittedMessage) error {
		token, err := t.Store.ClaimPausedIntentTx(r.Context(), tx, iid)
		if err != nil {
			return err
		}
		if token == "" {
			return db.ErrIntentStateConflict
		}
		visible := visibleTextFromCommitted(content.Parts, result.Mentions)
		outboxData.Token = token
		outboxData.RequestID = requestID
		outboxData.PlainText = visible
		humanTurn = userActivityWithAttachments("user", visible, nil)
		nodeID := iid
		humanTurn.NodeID = &nodeID
		humanTurn.MessageUID = messageUID
		humanTurn.ContentVersion = db.MentionContentVersion
		humanTurn.Parts = mustMarshalParts(content.Parts)
		id, appendErr := t.Store.AppendActivityTx(tx, humanTurn)
		if appendErr != nil {
			return appendErr
		}
		humanTurn.ID = id
		return nil
	}
	result, err := s.m.pg.SubmitMessage(r.Context(), submitIn, hook)
	if err != nil {
		if errors.Is(err, db.ErrIntentStateConflict) {
			writeErr(w, http.StatusConflict, "Only a paused Worker accepts messages; pause it first")
			return
		}
		writeMentionError(w, r, err)
		return
	}
	if !result.Created {
		writeWorkerMessageReceipt(w, http.StatusOK, "replayed", iid, requestID, result)
		return
	}
	s.engine.publishActivity(t, humanTurn)
	s.wakeMentionDispatcher()
	_, _, _ = s.dispatchCommittedOutboxNow(r.Context(), result.MessageUID, db.PipelineWorker)
	writeWorkerMessageReceipt(w, http.StatusOK, "accepted", iid, requestID, result)
}

func writeWorkerMessageReceipt(w http.ResponseWriter, status int, state string, intentID int64, requestID string, result *db.CommittedMessage) {
	body := map[string]any{
		"id":              intentID,
		"state":           "running",
		"accepted":        true,
		"status":          state,
		"request_id":      requestID,
		"message_uid":     result.MessageUID,
		"content_version": result.ContentVersion,
		"parts":           result.Parts,
		"mentions":        result.Mentions,
	}
	writeJSON(w, status, body)
}
