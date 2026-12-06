package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) proxyNodeStore() *db.ProxyNodeStore {
	if s.m.pg == nil {
		return nil
	}
	return s.m.pg.ProxyNodes()
}

func (s *Server) proxyEnabled() bool {
	return s.m.pg != nil
}

func writeProxyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrProxyNodeNotFound):
		writeErr(w, http.StatusNotFound, "proxy node not found")
	case errors.Is(err, db.ErrProxyNodeConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrProxyNodeInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func decodeProxyBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) proxyListNodes(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	filter := db.ProxyNodeFilter{
		Query:    q.Get("q"),
		Status:   q.Get("status"),
		Mode:     q.Get("mode"),
		Channel:  q.Get("channel"),
		Abnormal: q.Get("abnormal") == "true",
		Limit:    atoiDefault(q.Get("limit"), 200),
		Offset:   atoiDefault(q.Get("cursor"), 0),
	}
	if v := q.Get("company_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid company_id")
			return
		}
		filter.CompanyID = id
	}
	nodes, err := store.List(r.Context(), filter)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	next := filter.Offset + len(nodes)
	if len(nodes) < filter.Limit {
		next = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nodes, "next_cursor": next})
}

func (s *Server) proxyCreateNode(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req db.ProxyNodeCreate
	if !decodeProxyBody(w, r, &req) {
		return
	}
	node, err := store.Create(r.Context(), req, s.approver(r))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, node)
}

func (s *Server) proxyGetNode(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	node, err := store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	audit, err := store.ListAudit(r.Context(), node.ID, 50)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": node, "audit_tail": audit})
}

func (s *Server) proxyPatchNode(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var patch db.ProxyNodePatch
	if !decodeProxyBody(w, r, &patch) {
		return
	}
	node, err := store.Update(r.Context(), r.PathValue("id"), patch, s.approver(r))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) proxyApproveNode(w http.ResponseWriter, r *http.Request) {
	s.proxyLifecycleNoBody(w, r, func(store *db.ProxyNodeStore, id, actor string) (*db.ProxyNode, error) {
		return store.Approve(r.Context(), id, actor)
	})
}

func (s *Server) proxyRejectNode(w http.ResponseWriter, r *http.Request) {
	s.proxyLifecycleWithReason(w, r, func(store *db.ProxyNodeStore, id, reason, actor string) (*db.ProxyNode, error) {
		return store.Reject(r.Context(), id, reason, actor)
	})
}

func (s *Server) proxyDrainNode(w http.ResponseWriter, r *http.Request) {
	s.proxyLifecycleWithReason(w, r, func(store *db.ProxyNodeStore, id, reason, actor string) (*db.ProxyNode, error) {
		return store.Drain(r.Context(), id, reason, actor)
	})
}

func (s *Server) proxyRevokeNode(w http.ResponseWriter, r *http.Request) {
	s.proxyLifecycleWithReason(w, r, func(store *db.ProxyNodeStore, id, reason, actor string) (*db.ProxyNode, error) {
		return store.Revoke(r.Context(), id, reason, actor)
	})
}

func (s *Server) proxyLifecycleNoBody(
	w http.ResponseWriter, r *http.Request,
	fn func(*db.ProxyNodeStore, string, string) (*db.ProxyNode, error),
) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	node, err := fn(store, r.PathValue("id"), s.approver(r))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) proxyLifecycleWithReason(
	w http.ResponseWriter, r *http.Request,
	fn func(*db.ProxyNodeStore, string, string, string) (*db.ProxyNode, error),
) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !decodeProxyBody(w, r, &body) {
			return
		}
	}
	node, err := fn(store, r.PathValue("id"), strings.TrimSpace(body.Reason), s.approver(r))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) proxyNodeAudit(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	items, err := store.ListAudit(r.Context(), r.PathValue("id"), atoiDefault(r.URL.Query().Get("limit"), 100))
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": 0})
}

func (s *Server) proxyAccessAudit(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	now := time.Now()
	from, to := now.Add(-24*time.Hour), now
	var err error
	if v := q.Get("from"); v != "" {
		from, err = time.Parse(time.RFC3339, v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid from: use RFC3339")
			return
		}
	}
	if v := q.Get("to"); v != "" {
		to, err = time.Parse(time.RFC3339, v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid to: use RFC3339")
			return
		}
	}
	if to.Before(from) || to.Sub(from) > 31*24*time.Hour {
		writeErr(w, http.StatusBadRequest, "time range must be between 0 and 31 days")
		return
	}
	filter := db.ProxyAccessAuditFilter{
		Kind:     q.Get("kind"),
		Decision: q.Get("decision"),
		Query:    q.Get("q"),
		From:     from,
		To:       to,
		Limit:    atoiDefault(q.Get("limit"), 100),
	}
	if v := q.Get("company_id"); v != "" {
		filter.CompanyID, err = strconv.ParseInt(v, 10, 64)
		if err != nil || filter.CompanyID <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid company_id")
			return
		}
	}
	if v := q.Get("node_id"); v != "" {
		filter.RunnerID = v
	}
	if v := q.Get("task_id"); v != "" {
		filter.TaskID, err = strconv.ParseInt(v, 10, 64)
		if err != nil || filter.TaskID <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid task_id")
			return
		}
	}
	if filter.Kind != "" && filter.Kind != "connect" && filter.Kind != "dns" && filter.Kind != "handshake" {
		writeErr(w, http.StatusBadRequest, "invalid kind")
		return
	}
	if filter.Decision != "" && filter.Decision != "allow" && filter.Decision != "deny" {
		writeErr(w, http.StatusBadRequest, "invalid decision")
		return
	}
	items, err := store.ListAccessAudit(r.Context(), filter)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "next_cursor": 0,
		"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339),
	})
}

func (s *Server) proxySummary(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var companyID int64
	if v := r.URL.Query().Get("company_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid company_id")
			return
		}
		companyID = id
	}
	out, err := store.Summary(r.Context(), companyID)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// proxyCoverage is intentionally read-only and returns an empty matrix until
// authorization scope snapshots and runner reachability are populated by the
// agent enrollment slice. The summary still exposes the number of active
// authorizations so the UI can distinguish "not configured" from "no gaps".
func (s *Server) proxyCoverage(w http.ResponseWriter, r *http.Request) {
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var companyID int64
	if v := r.URL.Query().Get("company_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid company_id")
			return
		}
		companyID = id
	}
	var active int
	args := []any{}
	where := ""
	if companyID > 0 {
		where = " AND company_id=$1"
		args = append(args, companyID)
	}
	if err := s.m.pg.QueryRowContext(r.Context(), `
SELECT count(*)::int FROM company_authorizations
WHERE status='active' AND starts_at <= now() AND ends_at > now()`+where, args...).Scan(&active); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": map[string]int{
			"covered": 0, "gaps": 0, "overreach": 0, "unverified": active,
		},
		"items":          []any{},
		"authorizations": active,
		"note":           "authorization scope snapshots and reachability appear after the agent enrollment slice",
	})
}
