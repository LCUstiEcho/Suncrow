package server

import (
	"net/http"
	"strconv"
	"strings"
)

const defaultCompanyAssetAnalyticsDays = 30

func validCompanyAssetAnalyticsDays(days int) bool {
	return days == 7 || days == 30 || days == 90
}

// GET /api/companies/{id}/asset-analytics?days=30
func (s *Server) companyAssetAnalytics(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	cs := s.companyStore()
	if as == nil || cs == nil {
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
	company, err := cs.GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	analytics, err := as.CompanyAssetAnalytics(id, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, analytics)
}
