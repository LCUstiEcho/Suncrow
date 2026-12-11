package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

func (s *Server) registerAppTargetRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/assets/{id}/app-targets", perm.View, s.listAppNetworkTargets)
	s.handle(mux, "POST /api/assets/{id}/app-targets", perm.Operate, s.createAppNetworkTargets)
	s.handle(mux, "DELETE /api/assets/{id}/app-targets/{targetID}", perm.Operate, s.deleteAppNetworkTarget)
}

// GET /api/assets/{id}/app-targets
func (s *Server) listAppNetworkTargets(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	appID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || appID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	targets, err := store.ListAppNetworkTargets(appID)
	if errors.Is(err, db.ErrAppAssetMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": targets, "count": len(targets)})
}

type appNetworkTargetsReq struct {
	Targets []db.AppNetworkTargetInput `json:"targets"`
}

// POST /api/assets/{id}/app-targets
func (s *Server) createAppNetworkTargets(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	appID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || appID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	var body appNetworkTargetsReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	targets, err := store.UpsertAppNetworkTargets(appID, s.approver(r), body.Targets)
	switch {
	case errors.Is(err, db.ErrAppAssetMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrAppTargetInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"targets": targets, "count": len(targets)})
	}
}

// DELETE /api/assets/{id}/app-targets/{targetID}
func (s *Server) deleteAppNetworkTarget(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	appID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || appID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	targetID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("targetID")), 10, 64)
	if err != nil || targetID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid target id")
		return
	}
	err = store.DeleteAppNetworkTarget(appID, targetID)
	if errors.Is(err, db.ErrAppTargetMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
