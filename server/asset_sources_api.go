package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

// External asset-index connectors (FOFA). Configuration and API keys stay on
// the control plane; preview rows are persisted and imported by run id.

func (s *Server) assetSources(w http.ResponseWriter) *db.AssetSourceStore {
	pg := s.pg(w)
	if pg == nil {
		return nil
	}
	return pg.AssetSources()
}

// GET /api/asset-sources/fofa/status
func (s *Server) fofaStatus(w http.ResponseWriter, _ *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	cfg, err := store.GetConfig(db.AssetSourceFOFAKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// PUT /api/asset-sources/fofa/config
func (s *Server) fofaConfig(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		Enabled bool   `json:"enabled"`
		BaseURL string `json:"base_url"`
		Email   string `json:"email"`
		APIKey  string `json:"api_key"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	cfg, err := store.SaveConfig(db.AssetSourceFOFAKey, db.AssetSourceConfigInput{
		Enabled: body.Enabled, BaseURL: body.BaseURL, Email: body.Email,
		APIKey: body.APIKey, UpdatedBy: s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// POST /api/asset-sources/fofa/test
func (s *Server) fofaTest(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	email, key, baseURL, err := store.Credentials(db.AssetSourceFOFAKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	if email == "" || key == "" {
		writeErr(w, http.StatusBadRequest, "FOFA email and API key are not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := fofa.Client{BaseURL: baseURL, Email: email, APIKey: key}
	info, err := client.Info(ctx)
	if err != nil {
		_ = store.SetTestResult(db.AssetSourceFOFAKey, false, err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = store.SetTestResult(db.AssetSourceFOFAKey, true, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "info": info})
}

// GET /api/asset-sources/fofa/queries
func (s *Server) listFofaQueries(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	companyID, err := optionalPositiveInt64(r.URL.Query(), "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListQueries(companyID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"queries": items, "count": len(items)})
}

type fofaQueryBody struct {
	CompanyID int64    `json:"company_id"`
	Name      string   `json:"name"`
	Query     string   `json:"query"`
	Fields    []string `json:"fields"`
	Full      bool     `json:"full"`
	PageSize  int      `json:"page_size"`
}

func (b fofaQueryBody) input(createdBy string) db.AssetSourceQueryInput {
	return db.AssetSourceQueryInput{
		CompanyID: b.CompanyID,
		Name:      b.Name,
		Query:     b.Query,
		Fields:    strings.Join(b.Fields, ","),
		Full:      b.Full,
		PageSize:  b.PageSize,
		CreatedBy: createdBy,
	}
}

// POST /api/asset-sources/fofa/queries
func (s *Server) createFofaQuery(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body fofaQueryBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.CreateQuery(body.input(s.approver(r)))
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"query": item})
}

// PUT /api/asset-sources/fofa/queries/{id}
func (s *Server) updateFofaQuery(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA query id")
	if !ok {
		return
	}
	var body fofaQueryBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.UpdateQuery(id, body.input(s.approver(r)))
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": item})
}

// DELETE /api/asset-sources/fofa/queries/{id}
func (s *Server) deleteFofaQuery(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA query id")
	if !ok {
		return
	}
	if err := store.DeleteQuery(id); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// POST /api/asset-sources/fofa/search
func (s *Server) fofaSearch(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		QueryID   int64    `json:"query_id"`
		CompanyID int64    `json:"company_id"`
		Query     string   `json:"query"`
		Fields    []string `json:"fields"`
		Page      int      `json:"page"`
		Size      int      `json:"size"`
		Full      bool     `json:"full"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.Page == 0 {
		body.Page = 1
	}
	if body.Size == 0 {
		body.Size = 100
	}
	cfg, err := store.GetConfig(db.AssetSourceFOFAKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	if !cfg.Enabled || !cfg.Configured {
		writeErr(w, http.StatusBadRequest, "FOFA asset source is disabled or not configured")
		return
	}
	if body.QueryID > 0 {
		saved, err := store.GetQuery(body.QueryID)
		if err != nil {
			writeAssetSourceErr(w, err)
			return
		}
		if saved.CompanyID != nil && body.CompanyID > 0 && *saved.CompanyID != body.CompanyID {
			writeAssetSourceErr(w, fmt.Errorf("%w: saved query belongs to another company", db.ErrAssetSourceConflict))
			return
		}
		if strings.TrimSpace(body.Query) == "" {
			body.Query = saved.Query
		}
		if len(body.Fields) == 0 {
			body.Fields = splitCSV(saved.Fields)
		}
		if body.Size == 100 && saved.PageSize > 0 {
			body.Size = saved.PageSize
		}
		if !body.Full {
			body.Full = saved.Full
		}
		if body.CompanyID == 0 && saved.CompanyID != nil {
			body.CompanyID = *saved.CompanyID
		}
	}
	run, err := store.CreateRun(db.CreateAssetSourceRunReq{
		QueryID: body.QueryID, CompanyID: body.CompanyID, Query: body.Query,
		Fields: body.Fields, Full: body.Full, Page: body.Page, Size: body.Size,
		CreatedBy: s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	email, key, baseURL, err := store.Credentials(db.AssetSourceFOFAKey)
	if err != nil || email == "" || key == "" {
		if err == nil {
			err = fmt.Errorf("FOFA email and API key are not configured")
		}
		_ = store.FailRun(run.ID, err)
		run, _ = store.GetRun(run.ID)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "run": run})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	client := fofa.Client{BaseURL: baseURL, Email: email, APIKey: key}
	result, err := client.Search(ctx, body.Query, body.Fields, body.Page, body.Size, body.Full)
	if err != nil {
		_ = store.FailRun(run.ID, err)
		run, _ = store.GetRun(run.ID)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "run": run})
		return
	}
	rawURI := ""
	if saved, saveErr := s.saveFofaRaw(run.ID, result.Raw); saveErr == nil {
		rawURI = saved
	}
	if err := store.InsertRunItems(run.ID, result.Items); err != nil {
		_ = store.FailRun(run.ID, err)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := store.FinishRun(run.ID, result.Total, len(result.Items), result.ConsumedFPoint, rawURI); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	run, err = store.GetRun(run.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items, total, err := store.ListRunItems(run.ID, body.Size, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run": run, "items": items, "count": len(items), "stored": total,
		"total": result.Total, "page": body.Page, "size": body.Size,
	})
}

// POST /api/asset-sources/fofa/import
func (s *Server) fofaImport(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		RunID             int64    `json:"run_id"`
		CompanyID         int64    `json:"company_id"`
		ExternalIDs       []string `json:"external_ids"`
		ConfirmAuthorized bool     `json:"confirm_authorized"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	result, err := store.ImportRun(db.ImportAssetSourceRunReq{
		RunID: body.RunID, CompanyID: body.CompanyID, ExternalIDs: body.ExternalIDs,
		ConfirmAuthorized: body.ConfirmAuthorized, CreatedBy: s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// GET /api/asset-sources/fofa/runs
func (s *Server) listFofaRuns(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	companyID, err := optionalPositiveInt64(r.URL.Query(), "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListRuns(companyID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": items, "count": len(items)})
}

// GET /api/asset-sources/fofa/runs/{id}
func (s *Server) getFofaRun(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA run id")
	if !ok {
		return
	}
	run, err := store.GetRun(id)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

// GET /api/asset-sources/fofa/runs/{id}/items
func (s *Server) listFofaRunItems(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA run id")
	if !ok {
		return
	}
	if _, err := store.GetRun(id); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := store.ListRunItems(id, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "total": total})
}

func assetSourceID(w http.ResponseWriter, r *http.Request, message string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, message)
		return 0, false
	}
	return id, true
}

func decodeAssetSourceBody(w http.ResponseWriter, r *http.Request, value any) bool {
	if err := decode(w, r, value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return false
	}
	return true
}

func writeAssetSourceErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, db.ErrAssetSourceValidation):
		status = http.StatusBadRequest
	case errors.Is(err, db.ErrAssetSourceNotFound):
		status = http.StatusNotFound
	case errors.Is(err, db.ErrAssetSourceConflict):
		status = http.StatusConflict
	case errors.Is(err, fofa.ErrInvalidQuery):
		status = http.StatusBadRequest
	}
	writeErr(w, status, err.Error())
}

func (s *Server) saveFofaRaw(runID int64, raw []byte) (string, error) {
	if runID <= 0 || len(raw) == 0 {
		return "", nil
	}
	dir := filepath.Join(s.dataDir, "fofa")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("run-%d.json", runID)
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join("fofa", name)), nil
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
