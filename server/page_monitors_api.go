package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) listPageMonitors(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var companyID int64
	if raw := r.URL.Query().Get("company_id"); raw != "" {
		companyID, _ = strconv.ParseInt(raw, 10, 64)
	}
	monitors, err := s.m.pg.ListPageMonitors(companyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitors": monitors, "count": len(monitors)})
}

func (s *Server) createPageMonitor(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		CompanyID       int64  `json:"company_id"`
		URL             string `json:"url"`
		IntervalMinutes int    `json:"interval_minutes"`
		Enabled         *bool  `json:"enabled"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required")
		return
	}
	if _, err := s.m.pg.Companies().GetCompany(req.CompanyID); err != nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	rules, err := s.m.pg.Companies().GetScope(req.CompanyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !companyScopeAllowsURL(rules, req.URL) {
		writeErr(w, http.StatusBadRequest, "URL host is outside this company's scope rules")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	m, err := s.m.pg.CreatePageMonitor(db.CreatePageMonitorReq{
		CompanyID:       req.CompanyID,
		URL:             req.URL,
		IntervalMinutes: req.IntervalMinutes,
		Enabled:         enabled,
		CreatedBy:       "operator",
	})
	if err != nil {
		if errors.Is(err, db.ErrPageMonitorInvalid) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitor": m})
}

func (s *Server) getPageMonitor(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid monitor id")
		return
	}
	m, err := s.m.pg.GetPageMonitor(id)
	if err != nil {
		if errors.Is(err, db.ErrPageMonitorMissing) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitor": m})
}

func (s *Server) updatePageMonitor(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid monitor id")
		return
	}
	var req struct {
		IntervalMinutes int  `json:"interval_minutes"`
		Enabled         bool `json:"enabled"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	m, err := s.m.pg.UpdatePageMonitor(id, req.IntervalMinutes, req.Enabled)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrPageMonitorInvalid):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrPageMonitorMissing):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitor": m})
}

func (s *Server) deletePageMonitor(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid monitor id")
		return
	}
	deleted, err := s.m.pg.DeletePageMonitor(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) checkPageMonitorNow(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid monitor id")
		return
	}
	ok, err := s.m.pg.ForcePageMonitor(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "page monitor not found")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true})
}
