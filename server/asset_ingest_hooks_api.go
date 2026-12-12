package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

func (s *Server) registerAssetIngestHookRoutes(mux *apiMux) {
	s.handle(mux, "GET /api/scan/ingest-hooks", perm.View, s.listAssetIngestHooks)
	s.handle(mux, "POST /api/scan/ingest-hooks", perm.Operate, s.createAssetIngestHook)
	s.handle(mux, "PATCH /api/scan/ingest-hooks/{id}", perm.Operate, s.updateAssetIngestHook)
	s.handle(mux, "DELETE /api/scan/ingest-hooks/{id}", perm.Operate, s.deleteAssetIngestHook)
	s.handle(mux, "POST /api/scan/ingest-hooks/{id}/test", perm.Operate, s.testAssetIngestHook)
	s.handle(mux, "GET /api/scan/ingest-hooks/{id}/deliveries", perm.View, s.listAssetIngestHookDeliveries)
}

func (s *Server) assetIngestStore() *db.AssetIngestStore {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	return s.m.pg.AssetIngestHooks()
}

type assetIngestHookReq struct {
	Name        *string            `json:"name"`
	Enabled     *bool              `json:"enabled"`
	URL         *string            `json:"url"`
	Secret      *string            `json:"secret"`
	Headers     *map[string]string `json:"headers"`
	AssetTypes  *[]string          `json:"asset_types"`
	CompanyIDs  *[]int64           `json:"company_ids"`
	TimeoutMS   *int               `json:"timeout_ms"`
	MaxAttempts *int               `json:"max_attempts"`
}

func (s *Server) listAssetIngestHooks(w http.ResponseWriter, _ *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	hooks, err := store.ListHooks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hooks": hooks, "count": len(hooks)})
}

func (s *Server) createAssetIngestHook(w http.ResponseWriter, r *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body assetIngestHookReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if body.Name == nil || body.URL == nil {
		writeErr(w, http.StatusBadRequest, "name and url are required")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	secret := ""
	if body.Secret != nil {
		secret = *body.Secret
	}
	headers := map[string]string{}
	if body.Headers != nil {
		headers = *body.Headers
	}
	assetTypes := []string{}
	if body.AssetTypes != nil {
		assetTypes = *body.AssetTypes
	}
	companyIDs := []int64{}
	if body.CompanyIDs != nil {
		companyIDs = *body.CompanyIDs
	}
	timeoutMS, maxAttempts := 0, 0
	if body.TimeoutMS != nil {
		timeoutMS = *body.TimeoutMS
	}
	if body.MaxAttempts != nil {
		maxAttempts = *body.MaxAttempts
	}
	hook, err := store.CreateHook(*body.Name, *body.URL, secret, headers, assetTypes, companyIDs, timeoutMS, maxAttempts, enabled, s.approver(r))
	if errors.Is(err, db.ErrAssetIngestHookInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"hook": hook})
}

func (s *Server) updateAssetIngestHook(w http.ResponseWriter, r *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid hook id")
		return
	}
	var body assetIngestHookReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	hook, err := store.UpdateHook(id, db.AssetIngestHookUpdate{
		Name:        body.Name,
		Enabled:     body.Enabled,
		URL:         body.URL,
		Secret:      body.Secret,
		Headers:     body.Headers,
		AssetTypes:  body.AssetTypes,
		CompanyIDs:  body.CompanyIDs,
		TimeoutMS:   body.TimeoutMS,
		MaxAttempts: body.MaxAttempts,
	})
	switch {
	case errors.Is(err, db.ErrAssetIngestHookMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrAssetIngestHookInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"hook": hook})
	}
}

func (s *Server) deleteAssetIngestHook(w http.ResponseWriter, r *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid hook id")
		return
	}
	err = store.DeleteHook(id)
	if errors.Is(err, db.ErrAssetIngestHookMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) testAssetIngestHook(w http.ResponseWriter, r *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid hook id")
		return
	}
	cfg, err := store.GetHookConfig(id)
	if errors.Is(err, db.ErrAssetIngestHookMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	body, err := buildAssetIngestTestBody(cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	status, err := newAssetIngestDispatcher(s).send(r.Context(), cfg, 0, body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "status": status, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": status})
}

func (s *Server) listAssetIngestHookDeliveries(w http.ResponseWriter, r *http.Request) {
	store := s.assetIngestStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid hook id")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	items, err := store.ListDeliveries(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": items, "count": len(items)})
}
