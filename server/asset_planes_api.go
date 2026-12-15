package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) assetPlaneStore() *db.AssetPlaneStore {
	if s.m.pg == nil {
		return nil
	}
	return s.m.pg.AssetPlanes()
}

func (s *Server) ownerScopeForRequest(w http.ResponseWriter, r *http.Request) (db.AssetOwnerScope, bool) {
	q := r.URL.Query()
	companyID, _ := strconv.ParseInt(q.Get("company_id"), 10, 64)
	unassigned := q.Get("unassigned") == "1"
	scope, err := s.assetPlaneStore().ResolveOwnerScope(q.Get("owner_scope"), companyID, unassigned)
	if err != nil {
		if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
			writeErr(w, http.StatusNotFound, "owner scope not found")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return db.AssetOwnerScope{}, false
	}
	return scope, true
}

func (s *Server) assetPlaneOverview(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	out, err := store.Overview(plane, scope)
	if err != nil {
		if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func parseOptionalBool(raw string) *bool {
	if raw == "" {
		return nil
	}
	if raw == "1" || strings.EqualFold(raw, "true") {
		v := true
		return &v
	}
	if raw == "0" || strings.EqualFold(raw, "false") {
		v := false
		return &v
	}
	return nil
}

func (s *Server) listAssetPlaneItems(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit := atoiDefault(q.Get("limit"), 50)
	offset := atoiDefault(q.Get("offset"), 0)
	filter := db.AssetPlaneFilter{
		Plane:     plane,
		Owner:     scope,
		Type:      q.Get("type"),
		Query:     q.Get("q"),
		JoinState: q.Get("join_state"),
		Domain:    q.Get("domain"),
		FacetA:    q.Get("facet_a"),
		FacetB:    q.Get("facet_b"),
		Source:    q.Get("source"),
		Missing:   parseOptionalBool(q.Get("missing")),
		Limit:     limit,
		Offset:    offset,
	}
	result, err := store.ListItems(filter)
	if err != nil {
		if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if q.Get("facets") != "0" {
		facets, err := store.Facets(filter)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		result.Facets = facets
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) getAssetPlaneItem(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	detail, err := store.Detail(r.PathValue("plane"), scope, refID)
	if err != nil {
		if errors.Is(err, db.ErrAssetPlaneNotFound) {
			writeErr(w, http.StatusNotFound, "asset not found")
		} else if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) reassignAssetPlaneOwner(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	current, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		OwnerScope string `json:"owner_scope"`
		CompanyID  int64  `json:"company_id"`
		Unassigned bool   `json:"unassigned"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	target, err := store.ResolveOwnerScope(req.OwnerScope, req.CompanyID, req.Unassigned)
	if err != nil {
		if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
			writeErr(w, http.StatusNotFound, "owner scope not found")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	if target.Kind == "all" {
		writeErr(w, http.StatusBadRequest, "target owner scope must be a company or unassigned")
		return
	}
	detail, err := store.ReassignOwner(r.PathValue("plane"), current, refID, target, s.approver(r))
	if err != nil {
		switch {
		case errors.Is(err, db.ErrAssetPlaneNotFound):
			writeErr(w, http.StatusNotFound, "asset not found")
		case errors.Is(err, db.ErrAssetOwnerScopeNotFound):
			writeErr(w, http.StatusNotFound, "owner scope not found")
		case errors.Is(err, db.ErrAssetPlaneOwnerConflict):
			writeErr(w, http.StatusConflict, err.Error())
		case strings.HasPrefix(err.Error(), "invalid asset plane"):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
