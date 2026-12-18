package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
	"github.com/google/uuid"
)

type mentionErrorEnvelope struct {
	Error mentionErrorBody `json:"error"`
}

type mentionErrorBody struct {
	Code       string                   `json:"code"`
	MessageKey string                   `json:"message_key"`
	RequestID  string                   `json:"request_id"`
	Retryable  bool                     `json:"retryable"`
	Details    []db.MentionInputProblem `json:"details,omitempty"`
}

func mentionRequestID(r *http.Request) string {
	id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if id == "" || len(id) > 128 {
		id = "req_" + uuid.NewString()
	}
	return id
}

func writeMentionError(w http.ResponseWriter, r *http.Request, err error) {
	var inputErr *db.MentionInputError
	if !errors.As(err, &inputErr) {
		log.Printf("[mentions] %s %s: %v", r.Method, r.URL.Path, err)
		inputErr = &db.MentionInputError{Code: "service_unavailable", MessageKey: "mention.error.service_unavailable"}
	}
	status := http.StatusBadRequest
	retryable := false
	switch inputErr.Code {
	case "idempotency_conflict":
		status = http.StatusConflict
	case "mention_unavailable", "mention_context_too_large":
		status = http.StatusUnprocessableEntity
	case "service_unavailable":
		status = http.StatusServiceUnavailable
		retryable = true
	case "mention_limit_exceeded", "mention_unsupported_kind", "invalid_content":
		status = http.StatusBadRequest
	}
	writeJSON(w, status, mentionErrorEnvelope{Error: mentionErrorBody{
		Code:       inputErr.Code,
		MessageKey: inputErr.MessageKey,
		RequestID:  mentionRequestID(r),
		Retryable:  retryable,
		Details:    inputErr.Details,
	}})
}

func (s *Server) mentionCatalog(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, db.MentionCatalogDescriptors())
}

func parseMentionKinds(q map[string][]string) ([]string, string, error) {
	kinds := make([]string, 0)
	for _, raw := range q["kinds"] {
		for _, item := range strings.Split(raw, ",") {
			if item = strings.ToLower(strings.TrimSpace(item)); item != "" {
				kinds = append(kinds, item)
			}
		}
	}
	assetKind := ""
	for _, raw := range q["kind"] {
		for _, item := range strings.Split(raw, ",") {
			item = strings.ToLower(strings.TrimSpace(item))
			switch item {
			case "":
				continue
			case db.EntityKindAsset, db.EntityKindFinding, db.EntityKindCompany:
				kinds = append(kinds, item)
			case "endpoint", "ip", "app", "root_domain", "subdomain", "service":
				kinds = append(kinds, db.EntityKindAsset)
				assetKind = item
			default:
				return nil, "", &db.MentionInputError{Code: "mention_unsupported_kind", MessageKey: "mention.error.unsupported_kind"}
			}
		}
	}
	if raw := firstQuery(q, "asset_kind"); raw != "" {
		assetKind = strings.ToLower(strings.TrimSpace(raw))
	}
	return kinds, assetKind, nil
}

func firstQuery(q map[string][]string, key string) string {
	if values := q[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func mentionContextScopes(q map[string][]string) []string {
	out := make([]string, 0)
	for _, raw := range q["context_scopes"] {
		for _, scope := range strings.Split(raw, ",") {
			if scope = strings.TrimSpace(scope); scope != "" {
				out = append(out, scope)
			}
		}
	}
	return out
}

func (s *Server) searchMentionCandidates(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	q := r.URL.Query()
	kinds, assetKind, err := parseMentionKinds(q)
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	query := db.NormalizeMentionQuery(q.Get("q"))
	if utf8.RuneCountInString(query) > db.MaxMentionQueryRunes {
		writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.query_too_long"})
		return
	}
	limit := db.DefaultMentionLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, parseErr := strconv.Atoi(raw)
		if parseErr != nil || n <= 0 {
			writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.invalid_limit"})
			return
		}
		if n > db.MaxMentionLimit {
			n = db.MaxMentionLimit
		}
		limit = n
	}
	actorID := int64(0)
	if p := s.requestPrincipal(r); p != nil && p.User != nil {
		actorID = p.User.ID
	}
	result, err := pg.SearchMentions(r.Context(), db.MentionSearchParams{
		ActorID:       actorID,
		Query:         query,
		Kinds:         kinds,
		Plane:         q.Get("plane"),
		AssetKind:     assetKind,
		Severity:      q.Get("severity"),
		Status:        q.Get("status"),
		Limit:         limit,
		ContextScopes: mentionContextScopes(q),
	})
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
}

// searchChatMentions is the transition route for older first-party clients.
// It shares the new permission model, projection search and authoritative
// recheck; cursor pagination is deliberately gone.
func (s *Server) searchChatMentions(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("cursor")) != "" {
		writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.cursor_removed"})
		return
	}
	kinds, assetKind, err := parseMentionKinds(q)
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	query := db.NormalizeMentionQuery(q.Get("q"))
	if utf8.RuneCountInString(query) > db.MaxMentionQueryRunes {
		writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.query_too_long"})
		return
	}
	result, err := pg.SearchMentions(r.Context(), db.MentionSearchParams{
		Query: query, Kinds: kinds, AssetKind: assetKind, Limit: db.DefaultMentionLimit,
		ContextScopes: mentionContextScopes(q),
	})
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Deprecation", "true")
	writeJSON(w, http.StatusOK, map[string]any{
		"items":          result.Items,
		"next_cursor":    "",
		"has_more":       result.HasMore,
		"deprecated":     true,
		"schema_version": result.SchemaVersion,
	})
}

func (s *Server) mentionCurrentStatuses(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var ids []string
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var in struct {
			MessageUIDs []string `json:"message_uids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeMentionError(w, r, &db.MentionInputError{Code: "invalid_content", MessageKey: "mention.error.invalid_content"})
			return
		}
		ids = in.MessageUIDs
	} else {
		for _, raw := range r.URL.Query()["message_uid"] {
			for _, id := range strings.Split(raw, ",") {
				if id = strings.TrimSpace(id); id != "" {
					ids = append(ids, id)
				}
			}
		}
	}
	actorID := int64(0)
	if p := s.requestPrincipal(r); p != nil && p.User != nil {
		actorID = p.User.ID
	}
	items, err := pg.CurrentMentionStatuses(r.Context(), ids, actorID)
	if err != nil {
		writeMentionError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func registerMentionRoutes(s *Server, mux *apiMux) {
	s.handle(mux, "GET /api/mentions/catalog", perm.View, s.mentionCatalog)
	s.handle(mux, "GET /api/mentions", perm.Operate, s.searchMentionCandidates)
	s.handle(mux, "POST /api/mentions/current-status", perm.View, s.mentionCurrentStatuses)
	s.handle(mux, "GET /api/mentions/current-status", perm.View, s.mentionCurrentStatuses)
}
