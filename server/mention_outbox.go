package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/chatbridge"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

var errMentionDispatchBusy = errors.New("mention dispatch target is busy")

const maxMentionOutboxAttempts = 30

type mentionAgentEntryData struct {
	ConversationID int64            `json:"conversation_id"`
	ActorID        int64            `json:"actor_id,omitempty"`
	Attachments    []chatAttachment `json:"attachments,omitempty"`
	PlainText      string           `json:"plain_text,omitempty"`
}

type mentionBridgeEntryData struct {
	Kind     string `json:"kind"`
	ChatID   string `json:"chat_id"`
	ChatType string `json:"chat_type,omitempty"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name,omitempty"`
}

type mentionTaskEntryData struct {
	TaskID      string                  `json:"task_id"`
	ActorID     int64                   `json:"actor_id,omitempty"`
	Seg         *int                    `json:"seg,omitempty"`
	Attachments []chatAttachment        `json:"attachments,omitempty"`
	PlainText   string                  `json:"plain_text,omitempty"`
	Bridge      *mentionBridgeEntryData `json:"bridge,omitempty"`
}

type mentionWorkerEntryData struct {
	TaskID    string `json:"task_id"`
	IntentID  int64  `json:"intent_id"`
	Token     string `json:"claim_token"`
	RequestID string `json:"request_id"`
	ActorID   int64  `json:"actor_id,omitempty"`
	PlainText string `json:"plain_text,omitempty"`
}

type mentionSideEntryData struct {
	RequestID string `json:"request_id"`
}

func (s *Server) ensureMentionDispatcher() {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	s.mentionOnce.Do(func() {
		if s.ctx == nil {
			s.ctx = context.Background()
		}
		s.mentionWake = make(chan struct{}, 1)
		n, err := s.m.pg.RecoverMentionOutbox(s.ctx)
		if err != nil {
			log.Printf("[mentions] recover dispatch outbox: %v", err)
		} else if n > 0 {
			log.Printf("[mentions] recovered %d claimed dispatch row(s)", n)
		}
		go s.runMentionDispatcher(s.ctx)
	})
}

func (s *Server) wakeMentionDispatcher() {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	s.ensureMentionDispatcher()
	if s.mentionWake == nil {
		return
	}
	select {
	case s.mentionWake <- struct{}{}:
	default:
	}
}

func (s *Server) runMentionDispatcher(ctx context.Context) {
	pipelines := []string{db.PipelineAgent, db.PipelineTaskAgent, db.PipelineWorker, db.PipelineSideQuestion}
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	drain := func() {
		for ctx.Err() == nil {
			job, err := s.m.pg.ClaimMentionOutbox(ctx, pipelines)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("[mentions] claim dispatch outbox: %v", err)
				}
				return
			}
			if job == nil {
				return
			}
			go s.consumeMentionOutboxJob(*job)
		}
	}
	drain()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.mentionWake:
			drain()
		case <-ticker.C:
			drain()
		}
	}
}

func (s *Server) consumeMentionOutboxJob(job db.MessageOutboxJob) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[mentions] dispatch panic for %s/%s: %v", job.MessageUID, job.Pipeline, rec)
			s.retryMentionOutbox(job, fmt.Errorf("dispatch panic"), false)
		}
	}()
	_, _, err := s.executeMentionOutboxJob(job)
	if err == nil {
		return
	}
	permanent := errors.Is(err, errMentionDispatchPermanent)
	if errors.Is(err, errMentionDispatchBusy) {
		s.retryMentionOutbox(job, err, false)
		return
	}
	s.retryMentionOutbox(job, err, permanent)
}

var errMentionDispatchPermanent = errors.New("permanent mention dispatch failure")

func permanentMentionDispatch(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errMentionDispatchPermanent, fmt.Sprintf(format, args...))
}

func (s *Server) retryMentionOutbox(job db.MessageOutboxJob, cause error, permanent bool) {
	if job.Attempts >= maxMentionOutboxAttempts && !errors.Is(cause, errMentionDispatchBusy) {
		permanent = true
	}
	delay := time.Duration(1<<min(job.Attempts, 5)) * time.Second
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.m.pg.RetryMentionOutbox(ctx, job.MessageUID, job.Pipeline, cause.Error(), delay, permanent); err != nil {
		log.Printf("[mentions] mark outbox retry %s/%s: %v", job.MessageUID, job.Pipeline, err)
		return
	}
	log.Printf("[mentions] dispatch %s/%s attempt %d failed: %v", job.MessageUID, job.Pipeline, job.Attempts, cause)
	s.wakeMentionDispatcher()
}

func (s *Server) markMentionDispatchedWithRetry(messageUID, pipeline string) {
	for attempt := 0; attempt < 4; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := s.m.pg.MarkMentionOutboxDispatched(ctx, messageUID, pipeline)
		cancel()
		if err == nil {
			return
		}
		if attempt < 3 {
			time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
		} else {
			log.Printf("[mentions] mark dispatched %s/%s: %v", messageUID, pipeline, err)
		}
	}
}

func mentionPromptBudget(windowTokens int) int {
	if windowTokens <= 0 {
		windowTokens = 200_000
	}
	// Reserve a conservative slice for system prompt, history, tool schemas and
	// response output. The message itself may then use the remainder; runtime
	// compaction can reduce history further, while snapshot data stays fixed.
	reserve := windowTokens/3 + min(16_384, max(2_048, windowTokens/10))
	available := windowTokens - reserve
	if available < 2_048 {
		available = 2_048
	}
	chars := available * 3
	if chars < 8_192 {
		chars = 8_192
	}
	return chars
}

func decodeEntryData(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return errors.New("missing outbox entry data")
	}
	return json.Unmarshal(raw, target)
}

func (s *Server) executeMentionOutboxJob(job db.MessageOutboxJob) (mode, reply string, err error) {
	switch job.Pipeline {
	case db.PipelineAgent:
		return "", "", s.dispatchAgentMessage(job)
	case db.PipelineTaskAgent:
		return s.dispatchTaskAgentMessage(job)
	case db.PipelineWorker:
		return "", "", s.dispatchWorkerMessage(job)
	case db.PipelineSideQuestion:
		return "", "", s.dispatchSideQuestion(job)
	default:
		return "", "", permanentMentionDispatch("unsupported pipeline %q", job.Pipeline)
	}
}

func (s *Server) dispatchAgentMessage(job db.MessageOutboxJob) error {
	var data mentionAgentEntryData
	if err := decodeEntryData(job.EntryData, &data); err != nil || data.ConversationID <= 0 {
		return permanentMentionDispatch("invalid agent outbox data")
	}
	c, err := s.m.pg.GetConversation(data.ConversationID)
	if err != nil {
		return err
	}
	if c == nil {
		return permanentMentionDispatch("conversation no longer exists")
	}
	busyKey := s.convBusyKey(c.ID)
	s.chatMu.Lock()
	busy := s.chatBusy[busyKey]
	if !busy {
		s.chatBusy[busyKey] = true
	}
	s.chatMu.Unlock()
	if busy {
		return errMentionDispatchBusy
	}
	releaseBusy := true
	defer func() {
		if releaseBusy {
			s.chatMu.Lock()
			delete(s.chatBusy, busyKey)
			s.chatMu.Unlock()
		}
	}()
	ca := s.resolveChatAgent(c)
	if ca == nil {
		return errMentionDispatchBusy
	}
	mentionPrompt, err := s.m.pg.BuildMentionPrompt(context.Background(), job.MessageUID, mentionPromptBudget(ca.ContextWindowTokens()))
	if err != nil {
		if errors.Is(err, db.ErrMentionPromptBudget) {
			return permanentMentionDispatch("context window exceeded")
		}
		return err
	}
	baseDir := filepath.Join(s.m.dir, "sessions", busyKey)
	agentMessage := composeAgentMessage(mentionPrompt, data.Attachments, baseDir)
	ctx, cancel := s.agentChatRunContext(c.ID, busyKey, data.ActorID)
	if data.PlainText != "" {
		ctx = intercept.WithReviewContext(ctx, "", intercept.ReviewBackground{Source: intercept.BackgroundUserMessage, Text: data.PlainText})
	}
	releaseBusy = false
	s.conversationWG.Add(1)
	go func() {
		defer s.conversationWG.Done()
		s.runConversationTurn(ctx, cancel, c, agentMessage, busyKey)
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineAgent)
	}()
	return nil
}

// agentChatRunContext builds the per-run context of a human chat turn. actorID
// is the authenticated sender recorded on the outbox job by the HTTP/IM entry
// (server-owned); it rides on the run as RunActor so tools such as spawn_task
// can record the task initiator without accepting it from model arguments. It
// grants nothing else: ingest company scope and caller identity stay separate.
func (s *Server) agentChatRunContext(convID int64, busyKey string, actorID int64) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := s.conversationRunContext(convID, busyKey)
	ctx = agent.WithRunActor(ctx, actorID)
	ctx = agent.WithIngestAllowedCompanies(ctx, s.ingestCompaniesForActor(actorID))
	return ctx, cancel
}

func (s *Server) ingestCompaniesForActor(actorID int64) []int64 {
	if actorID <= 0 || s.m == nil || s.m.pg == nil {
		return nil
	}
	u, err := s.m.pg.GetUserByID(actorID)
	if err != nil || u == nil || !perm.ForRole(u.Role).Has(perm.Operate) {
		return nil
	}
	companies, err := s.m.pg.Companies().ListCompanies()
	if err != nil {
		return nil
	}
	out := make([]int64, 0, len(companies))
	for _, company := range companies {
		if company != nil && company.ID > 0 {
			out = append(out, company.ID)
		}
	}
	return out
}

func (s *Server) dispatchTaskAgentMessage(job db.MessageOutboxJob) (mode, reply string, err error) {
	var data mentionTaskEntryData
	if err := decodeEntryData(job.EntryData, &data); err != nil || strings.TrimSpace(data.TaskID) == "" {
		return "", "", permanentMentionDispatch("invalid task-agent outbox data")
	}
	t := s.m.ResolveTask(data.TaskID)
	if t == nil {
		return "", "", permanentMentionDispatch("task no longer exists")
	}
	if s.engine.IsDeleting(t.ID) {
		return "", "", permanentMentionDispatch("task is being deleted")
	}
	window := 0
	if s.taskRuntimeAvailable(t, "mainagent") {
		if ma := s.agentsForTask(t).main; ma != nil {
			window = ma.ContextWindowTokens()
		}
	}
	mentionPrompt, err := s.m.pg.BuildMentionPrompt(context.Background(), job.MessageUID, mentionPromptBudget(window))
	if err != nil {
		if errors.Is(err, db.ErrMentionPromptBudget) {
			return "", "", permanentMentionDispatch("context window exceeded")
		}
		return "", "", err
	}
	mainDir := agent.EnsureRunDir(s.m.dir, taskNumericID(t.ID), 0)
	agentMessage := composeAgentMessage(mentionPrompt, data.Attachments, mainDir)
	turn := taskChatTurn{
		Message:        data.PlainText,
		AgentMessage:   agentMessage,
		Attachments:    data.Attachments,
		Seg:            data.Seg,
		MessageUID:     job.MessageUID,
		ContentVersion: db.MentionContentVersion,
		Committed:      true,
		TurnFinished: func(answer string, turnErr error) {
			s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineTaskAgent)
			if data.Bridge != nil {
				s.bridgeRelayAnswer(chatbridge.Request{
					Kind: data.Bridge.Kind, ChatID: data.Bridge.ChatID, ChatType: data.Bridge.ChatType,
					UserID: data.Bridge.UserID, UserName: data.Bridge.UserName,
				}, t.ID, answer, turnErr)
			}
		},
	}
	mode, reply, err = s.startTaskChat(t, turn)
	if err != nil {
		if errors.Is(err, errTaskChatBusy) {
			return "", "", errMentionDispatchBusy
		}
		if errors.Is(err, errTaskChatDeleting) {
			return "", "", errMentionDispatchBusy
		}
		return "", "", err
	}
	if mode == "rule" {
		// Rule mode completes synchronously: mark the message dispatched here so
		// bridge callers can return the sanitized rule reply in the HTTP result.
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineTaskAgent)
		return mode, reply, nil
	}
	return mode, "", nil
}

func taskNumericID(id string) int64 {
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

func (s *Server) dispatchWorkerMessage(job db.MessageOutboxJob) error {
	var data mentionWorkerEntryData
	if err := decodeEntryData(job.EntryData, &data); err != nil || data.IntentID <= 0 || data.Token == "" {
		return permanentMentionDispatch("invalid worker outbox data")
	}
	t := s.m.ResolveTask(data.TaskID)
	if t == nil {
		return permanentMentionDispatch("task no longer exists")
	}
	if s.engine.IsDeleting(t.ID) {
		return permanentMentionDispatch("task is being deleted")
	}
	lifecycle := t.lifecycleSnapshot()
	if isTerminalStatus(lifecycle.Status) {
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineWorker)
		return nil
	}
	if lifecycle.Paused || lifecycle.Queued || s.engine.IsPaused(t.ID) || s.engine.isSettling(t.ID) {
		return errMentionDispatchBusy
	}

	claimState, err := t.Store.EnsureMentionWorkerClaim(context.Background(), data.IntentID, data.Token)
	if err != nil {
		return err
	}
	switch claimState {
	case db.MentionWorkerClaimSettled:
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineWorker)
		return nil
	case db.MentionWorkerClaimLost, db.MentionWorkerClaimMissing:
		return permanentMentionDispatch("worker claim lost")
	case db.MentionWorkerClaimBusy:
		return errMentionDispatchBusy
	case db.MentionWorkerClaimActive, db.MentionWorkerClaimRecovered:
	default:
		return errMentionDispatchBusy
	}

	_, worker := s.engine.snapshotFor(t)
	if worker == nil {
		return errMentionDispatchBusy
	}
	mentionPrompt, err := s.m.pg.BuildMentionPrompt(context.Background(), job.MessageUID, mentionPromptBudget(worker.ContextWindowTokens()))
	if err != nil {
		if errors.Is(err, db.ErrMentionPromptBudget) {
			return permanentMentionDispatch("context window exceeded")
		}
		return err
	}
	err = s.engine.RunClaimedIntent(s.ctx, t, data.IntentID, data.Token, data.RequestID, mentionPrompt, func() {
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineWorker)
	})
	if err != nil {
		if errors.Is(err, db.ErrIntentClaimLost) {
			return permanentMentionDispatch("worker claim lost")
		}
		if s.engine.IsDeleting(t.ID) {
			return permanentMentionDispatch("task is being deleted")
		}
		return errMentionDispatchBusy
	}
	return nil
}

func (s *Server) dispatchSideQuestion(job db.MessageOutboxJob) error {
	var data mentionSideEntryData
	if err := decodeEntryData(job.EntryData, &data); err != nil || data.RequestID == "" {
		return permanentMentionDispatch("invalid side-question outbox data")
	}
	e, err := s.m.pg.SideRequest(context.Background(), data.RequestID)
	if err != nil {
		return err
	}
	if e == nil {
		return permanentMentionDispatch("side request no longer exists")
	}
	if !e.Running() {
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineSideQuestion)
		return nil
	}
	if s.side == nil {
		return errMentionDispatchBusy
	}
	s.side.mu.Lock()
	if _, active := s.side.runs[e.ID]; active {
		s.side.mu.Unlock()
		return errMentionDispatchBusy
	}
	full := len(s.side.runs) >= 4
	s.side.mu.Unlock()
	if full {
		return errMentionDispatchBusy
	}
	snapshot, err := s.m.pg.SideRequestSnapshot(context.Background(), e.ID)
	if err != nil {
		return err
	}
	if snapshot == nil {
		return permanentMentionDispatch("side-question snapshot missing")
	}
	provider, err := s.sideProvider(snapshot.Model)
	if err != nil {
		failed := *e
		failed.Status = "failed"
		failed.Error = err.Error()
		failed.Sequence++
		_, _ = s.m.pg.UpdateSideRequest(context.Background(), failed)
		return permanentMentionDispatch("side-question provider unavailable")
	}
	agentPrompt := e.AgentPrompt
	if agentPrompt == "" {
		agentPrompt, err = s.m.pg.BuildMentionPrompt(context.Background(), job.MessageUID, mentionPromptBudget(snapshot.Model.WindowTokens))
		if err != nil {
			return permanentMentionDispatch("side-question prompt unavailable")
		}
	}
	ctx, cancel := context.WithTimeout(s.ctx, 120*time.Second)
	s.side.mu.Lock()
	s.side.runs[e.ID] = sideRun{key: e.SessionKey, parent: snapshot.Parent, cancel: cancel, done: make(chan struct{})}
	s.side.mu.Unlock()
	go func() {
		s.runSide(ctx, cancel, *e, snapshot.Parent, provider, *snapshot, agentPrompt)
		s.markMentionDispatchedWithRetry(job.MessageUID, db.PipelineSideQuestion)
	}()
	return nil
}

// dispatchCommittedOutboxNow lets request handlers start a freshly committed
// job immediately and, for task rule mode, return its synchronous reply.
func (s *Server) dispatchCommittedOutboxNow(ctx context.Context, messageUID, pipeline string) (mode, reply string, claimed bool) {
	if s.m == nil || s.m.pg == nil {
		return "", "", false
	}
	job, err := s.m.pg.ClaimMentionOutboxMessage(ctx, messageUID, pipeline)
	if err != nil {
		log.Printf("[mentions] direct claim %s/%s: %v", messageUID, pipeline, err)
		s.wakeMentionDispatcher()
		return "", "", false
	}
	if job == nil {
		return "", "", false
	}
	mode, reply, err = s.executeMentionOutboxJob(*job)
	if err == nil {
		return mode, reply, true
	}
	s.retryMentionOutbox(*job, err, errors.Is(err, errMentionDispatchPermanent))
	return "", "", true
}
