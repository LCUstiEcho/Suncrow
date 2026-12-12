package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) listWebFingerprintRules(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	rules, err := s.m.pg.ListWebFingerprintRules()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	packages, err := s.m.pg.ListWebFingerprintExpressionPackages()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules, "packages": packages})
}

func (s *Server) listWebFingerprintExpressions(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	rules, total, err := s.m.pg.ListWebFingerprintExpressionRulesPage(
		r.URL.Query().Get("q"),
		r.URL.Query().Get("category"),
		r.URL.Query().Get("company"),
		size,
		(page-1)*size,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	facets, err := s.m.pg.ListWebFingerprintExpressionFacets(40)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rules": rules, "total": total, "page": page, "page_size": size,
		"facets": facets,
	})
}

func (s *Server) createWebFingerprintRule(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req db.WebFingerprintRule
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	rule, err := s.m.pg.CreateWebFingerprintRule(req)
	if err != nil {
		if errors.Is(err, db.ErrWebFingerprintInvalid) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) updateWebFingerprintRule(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	var req db.WebFingerprintRule
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	rule, err := s.m.pg.UpdateWebFingerprintRule(id, req)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrWebFingerprintInvalid):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrWebFingerprintMissing):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) deleteWebFingerprintRule(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid rule id")
		return
	}
	deleted, err := s.m.pg.DeleteWebFingerprintRule(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}
