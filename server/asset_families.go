package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// GET /api/assets/families
func (s *Server) listAssetFamilies(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	companyID, _ := strconv.ParseInt(q.Get("company_id"), 10, 64)
	unassigned := q.Get("unassigned") == "1"
	if unassigned && companyID > 0 {
		writeErr(w, http.StatusBadRequest, "unassigned and company_id are mutually exclusive")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	families, total, err := as.ListAssetFamilies(r.Context(), companyID, unassigned, q.Get("q"), limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(families), "total": total, "families": families,
	})
}

// GET /api/assets/family?root_domain=example.com
func (s *Server) getAssetFamily(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	root := strings.TrimSpace(q.Get("root_domain"))
	if root == "" {
		writeErr(w, http.StatusBadRequest, "root_domain is required")
		return
	}
	normalized, err := db.NormalizeAssetDomain(root)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid root_domain: "+err.Error())
		return
	}
	root = normalized
	companyID, _ := strconv.ParseInt(q.Get("company_id"), 10, 64)
	unassigned := q.Get("unassigned") == "1"
	if unassigned && companyID > 0 {
		writeErr(w, http.StatusBadRequest, "unassigned and company_id are mutually exclusive")
		return
	}
	perType, _ := strconv.Atoi(q.Get("per_type"))
	family, err := as.GetAssetFamily(r.Context(), companyID, unassigned, root, perType)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"family": family})
}
