package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) authorizationStore() *db.CompanyAuthorizationStore {
	if s.m.pg == nil {
		return nil
	}
	return s.m.pg.Authorizations()
}

func writeAuthorizationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrCompanyAuthorizationNotFound), errors.Is(err, db.ErrCompanyNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCompanyAuthorizationConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrCompanyAuthorizationInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func companyIDFromPath(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, db.ErrCompanyAuthorizationInvalid
	}
	return id, nil
}

// companyListAuthorizations handles GET /api/companies/{id}/authorizations.
func (s *Server) companyListAuthorizations(w http.ResponseWriter, r *http.Request) {
	store := s.authorizationStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid company id")
		return
	}
	items, err := store.List(r.Context(), companyID)
	if err != nil {
		writeAuthorizationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// companyCreateAuthorization handles POST /api/companies/{id}/authorizations.
func (s *Server) companyCreateAuthorization(w http.ResponseWriter, r *http.Request) {
	store := s.authorizationStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid company id")
		return
	}
	var req db.CompanyAuthorizationCreate
	if !decodeProxyBody(w, r, &req) {
		return
	}
	item, err := store.Create(r.Context(), companyID, req, s.approver(r))
	if err != nil {
		writeAuthorizationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

// companyRevokeAuthorization handles
// POST /api/companies/{id}/authorizations/{authorization_id}/revoke.
func (s *Server) companyRevokeAuthorization(w http.ResponseWriter, r *http.Request) {
	store := s.authorizationStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, err := companyIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid company id")
		return
	}
	authID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("authorization_id")), 10, 64)
	if err != nil || authID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid authorization id")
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
	item, err := store.Revoke(r.Context(), companyID, authID, body.Reason, s.approver(r))
	if err != nil {
		writeAuthorizationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
