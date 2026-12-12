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
	s.handle(mux, "GET /api/scan/collection-plugins/sources", perm.View, s.listCollectionPluginSources)
	s.handle(mux, "POST /api/scan/collection-plugins/sources", perm.SystemAdmin, s.createCollectionPluginSource)
	s.handle(mux, "PATCH /api/scan/collection-plugins/sources/{id}", perm.SystemAdmin, s.updateCollectionPluginSource)
	s.handle(mux, "POST /api/scan/collection-plugins/sources/{id}/delete", perm.SystemAdmin, s.deleteCollectionPluginSource)
	s.handle(mux, "POST /api/scan/collection-plugins/sources/{id}/sync", perm.SystemAdmin, s.syncCollectionPluginSource)
	s.handle(mux, "POST /api/scan/collection-plugins/sources/{id}/sync-revocations", perm.SystemAdmin, s.syncCollectionPluginRevocations)
	s.handle(mux, "GET /api/scan/collection-plugins/catalog", perm.View, s.listCollectionPluginCatalog)
	s.handle(mux, "POST /api/scan/collection-plugins/catalog/{id}/review", perm.SystemAdmin, s.reviewCollectionPluginCatalog)
	s.handle(mux, "POST /api/scan/collection-plugins/catalog/{id}/install", perm.SystemAdmin, s.installCollectionPluginCatalog)
	s.handle(mux, "GET /api/scan/collection-plugins/revocations", perm.View, s.listCollectionPluginRevocations)
	s.handle(mux, "POST /api/scan/collection-plugins/revocations", perm.SystemAdmin, s.revokeCollectionPlugin)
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
	plugin, err := store.SetCollectionPluginEnabledBy(id, body.Enabled, s.approver(r))
	if errors.Is(err, db.ErrCollectionPluginMissing) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, db.ErrCollectionPluginRevoked) {
		writeErr(w, http.StatusConflict, err.Error())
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
	case errors.Is(err, db.ErrCollectionPluginRevoked):
		writeErr(w, http.StatusConflict, err.Error())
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

func (s *Server) listCollectionPluginSources(w http.ResponseWriter, _ *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	sources, err := store.ListCollectionPluginSources()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources, "count": len(sources)})
}

type collectionPluginSourceReq struct {
	Name                string `json:"name"`
	IndexURL            string `json:"index_url"`
	RevocationURL       string `json:"revocation_url"`
	RequireSignature    *bool  `json:"require_signature"`
	AutoApprove         bool   `json:"auto_approve"`
	AllowHTTP           bool   `json:"allow_http"`
	Enabled             *bool  `json:"enabled"`
	SyncIntervalMinutes *int   `json:"sync_interval_minutes"`
}

func collectionPluginSourceValues(body collectionPluginSourceReq) (bool, bool) {
	requireSignature := true
	if body.RequireSignature != nil {
		requireSignature = *body.RequireSignature
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	return requireSignature, enabled
}

func collectionPluginSyncInterval(body collectionPluginSourceReq) int {
	if body.SyncIntervalMinutes == nil {
		return db.CollectionPluginDefaultSyncIntervalMinutes
	}
	return *body.SyncIntervalMinutes
}

func (s *Server) createCollectionPluginSource(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	var body collectionPluginSourceReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	requireSignature, enabled := collectionPluginSourceValues(body)
	source, err := store.CreateCollectionPluginSource(body.Name, body.IndexURL, body.RevocationURL,
		requireSignature, body.AutoApprove, body.AllowHTTP, enabled,
		collectionPluginSyncInterval(body), s.approver(r))
	if errors.Is(err, db.ErrCollectionPluginSourceInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"source": source})
}

func (s *Server) updateCollectionPluginSource(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	var body collectionPluginSourceReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	requireSignature, enabled := collectionPluginSourceValues(body)
	source, err := store.UpdateCollectionPluginSource(id, body.Name, body.IndexURL, body.RevocationURL,
		requireSignature, body.AutoApprove, body.AllowHTTP, enabled,
		collectionPluginSyncInterval(body))
	switch {
	case errors.Is(err, db.ErrCollectionPluginSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginSourceInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"source": source})
	}
}

func (s *Server) deleteCollectionPluginSource(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	err = store.DeleteCollectionPluginSource(id)
	switch {
	case errors.Is(err, db.ErrCollectionPluginSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func (s *Server) syncCollectionPluginSource(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	summary, err := store.SyncCollectionPluginSource(ctx, id, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginSourceInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collector.ErrInvalidIndex):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collector.ErrInvalidSignature):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginKey):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCollectionPluginCatalogConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"summary": summary})
	}
}

func (s *Server) listCollectionPluginCatalog(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	sourceID, _ := strconv.ParseInt(r.URL.Query().Get("source_id"), 10, 64)
	entries, err := store.ListCollectionPluginCatalog(sourceID, r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"catalog": entries, "count": len(entries)})
}

func (s *Server) reviewCollectionPluginCatalog(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid catalog id")
		return
	}
	var body struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	entry, err := store.ReviewCollectionPluginCatalogEntry(r.Context(), id, body.Approve, body.Note, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginCatalogMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginCatalogConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"catalog": entry})
	}
}

func (s *Server) installCollectionPluginCatalog(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid catalog id")
		return
	}
	var body struct {
		Enable bool `json:"enable"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	plugin, err := store.InstallCollectionPluginCatalogEntry(r.Context(), id, body.Enable, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginCatalogMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrCollectionPluginRevoked):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrCollectionPluginCatalogConflict),
		errors.Is(err, db.ErrCollectionPluginInvalid),
		errors.Is(err, collector.ErrInvalidManifest),
		errors.Is(err, collector.ErrInvalidSignature),
		errors.Is(err, db.ErrCollectionPluginKey):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"plugin": plugin})
	}
}

func (s *Server) syncCollectionPluginRevocations(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid source id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	summary, err := store.SyncCollectionPluginRevocations(ctx, id, s.approver(r))
	switch {
	case errors.Is(err, db.ErrCollectionPluginSourceMissing):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, collector.ErrInvalidRevocation),
		errors.Is(err, collector.ErrInvalidSignature),
		errors.Is(err, db.ErrCollectionPluginKey):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"summary": summary})
	}
}

func (s *Server) listCollectionPluginRevocations(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListCollectionPluginRevocations(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revocations": items, "count": len(items)})
}

func (s *Server) revokeCollectionPlugin(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	var body struct {
		Slug           string `json:"slug"`
		Version        string `json:"version"`
		ManifestSHA256 string `json:"manifest_sha256"`
		Reason         string `json:"reason"`
		Severity       string `json:"severity"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	item, disabled, err := store.RevokeCollectionPlugin(r.Context(), body.Slug, body.Version,
		body.ManifestSHA256, body.Reason, body.Severity, s.approver(r))
	switch {
	case errors.Is(err, collector.ErrInvalidRevocation):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"revocation": item, "disabled": disabled})
	}
}
