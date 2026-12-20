package server

import (
	"net/http"
	"strconv"
	"strings"
)

// GET /api/companies/{id}/summary?days=30
func (s *Server) companySummary(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	days := defaultCompanyAssetAnalyticsDays
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		parsed, convErr := strconv.Atoi(raw)
		if convErr != nil || !validCompanyAssetAnalyticsDays(parsed) {
			writeErr(w, http.StatusBadRequest, "invalid_days")
			return
		}
		days = parsed
	}
	company, err := s.companyStore().GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	summary, err := s.m.pg.CompanyDecisionSummary(r.Context(), id, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
