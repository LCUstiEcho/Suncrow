package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/collector"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

func (s *Server) registerCollectionPluginRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/scan/collection-plugins", perm.View, s.listCollectionPlugins)
	s.handle(mux, "POST /api/scan/collection-plugins/import", perm.Operate, s.importCollectionPlugin)
	s.handle(mux, "PATCH /api/scan/collection-plugins/{id}", perm.Operate, s.updateCollectionPlugin)
	s.handle(mux, "GET /api/scan/collection-plugins/{id}/runs", perm.View, s.listCollectionPluginRuns)
	s.handle(mux, "POST /api/scan/collection-plugins/{id}/run", perm.Operate, s.runCollectionPlugin)
	s.handle(mux, "GET /api/scan/collection-plugins/{id}/credentials", perm.View, s.getCollectionPluginCredentials)
	s.handle(mux, "PUT /api/scan/collection-plugins/{id}/credentials", perm.Operate, s.setCollectionPluginCredentials)
	s.handle(mux, "DELETE /api/scan/collection-plugins/{id}/credentials", perm.Operate, s.deleteCollectionPluginCredentials)
	s.handle(mux, "GET /api/scan/collection-plugins/keys", perm.SystemAdmin, s.listCollectionPluginKeys)
	s.handle(mux, "POST /api/scan/collection-plugins/keys", perm.SystemAdmin, s.registerCollectionPluginKey)
}

func (s *Server) listCollectionPlugins(w http.ResponseWriter, _ *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	items, err := store.ListCollectionPlugins()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": items, "count": len(items)})
}

type importCollectionPluginReq struct {
	Manifest            collector.Manifest `json:"manifest"`
	Signature           string             `json:"signature"`
	KeyID               string             `json:"key_id"`
	AcknowledgeUnsigned bool               `json:"acknowledge_unsigned"`
}

func (s *Server) importCollectionPlugin(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	var body importCollectionPluginReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	plugin, err := store.ImportCollectionPlugin(body.Manifest, body.Signature, body.KeyID,
		body.AcknowledgeUnsigned, s.approver(r))
	switch {
	case errors.Is(err, collector.ErrInvalidManifest):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collector.ErrInvalidSignature):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginKey):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"plugin": plugin})
	}
}

func (s *Server) updateCollectionPlugin(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	plugin, err := store.SetCollectionPluginEnabled(id, body.Enabled)
	if errors.Is(err, db.ErrCollectionPluginMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": plugin})
}

func (s *Server) listCollectionPluginRuns(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := store.ListCollectionPluginRuns(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "count": len(runs)})
}

func (s *Server) runCollectionPlugin(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	var body struct {
		CompanyID int64    `json:"company_id"`
		Targets   []string `json:"targets"`
		DryRun    bool     `json:"dry_run"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	result, err := store.RunCollectionPlugin(ctx, id, body.CompanyID, body.Targets, body.DryRun, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginCredentialsMissing):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginKey):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collector.ErrInvalidSignature):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collector.ErrInvalidManifest):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil && result != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"result": result, "error": err.Error()})
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"result": result})
	}
}

func (s *Server) getCollectionPluginCredentials(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	credential, err := store.GetCollectionPluginCredentials(id)
	switch {
	case errors.Is(err, db.ErrCollectionPluginCredentialsMissing):
		writeJSON(w, http.StatusOK, map[string]any{"credential": nil})
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"credential": credential})
	}
}

func (s *Server) setCollectionPluginCredentials(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	var body struct {
		Values map[string]string `json:"values"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	credential, err := store.SetCollectionPluginCredentials(id, body.Values, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"credential": credential})
	}
}

func (s *Server) deleteCollectionPluginCredentials(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	err = store.DeleteCollectionPluginCredentials(id)
	switch {
	case errors.Is(err, db.ErrCollectionPluginCredentialsMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func (s *Server) listCollectionPluginKeys(w http.ResponseWriter, _ *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	keys, err := store.ListCollectionPluginKeys()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys, "count": len(keys)})
}

func (s *Server) registerCollectionPluginKey(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	var body struct {
		KeyID     string `json:"key_id"`
		Label     string `json:"label"`
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	key, err := store.RegisterCollectionPluginKey(body.KeyID, body.Label, body.PublicKey, s.approver(r))
	if errors.Is(err, db.ErrCollectionPluginInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": key})
}
