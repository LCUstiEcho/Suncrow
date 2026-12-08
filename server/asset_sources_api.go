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
	if key == "" {
		writeErr(w, http.StatusBadRequest, "FOFA API key is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := fofa.Client{BaseURL: baseURL, Email: email, APIKey: key}
	info, err := client.Info(ctx)
	if err != nil {
		_ = store.SetTestResult(db.AssetSourceFOFAKey, false, err.Error(), nil)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = store.SetTestResult(db.AssetSourceFOFAKey, true, "", info)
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
	var body fofaSearchBody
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
	if err := s.applySavedFofaQuery(store, &body); err != nil {
		writeAssetSourceErr(w, err)
		return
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
	if err != nil || key == "" {
		if err == nil {
			err = fmt.Errorf("FOFA API key is not configured")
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
	if len(result.Fields) > 0 {
		_ = store.UpdateRunFields(run.ID, result.Fields)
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
		"fields": result.Fields, "dropped_fields": result.DroppedFields,
	})
}

type fofaSearchBody struct {
	QueryID   int64    `json:"query_id"`
	CompanyID int64    `json:"company_id"`
	Query     string   `json:"query"`
	Fields    []string `json:"fields"`
	Page      int      `json:"page"`
	Size      int      `json:"size"`
	Full      bool     `json:"full"`
}

// applySavedFofaQuery merges a saved query over the request when the caller
// only supplied a query_id. Explicit request values always win.
func (s *Server) applySavedFofaQuery(store *db.AssetSourceStore, body *fofaSearchBody) error {
	if body.QueryID <= 0 {
		return nil
	}
	saved, err := store.GetQuery(body.QueryID)
	if err != nil {
		return err
	}
	if saved.CompanyID != nil && body.CompanyID > 0 && *saved.CompanyID != body.CompanyID {
		return fmt.Errorf("%w: saved query belongs to another company", db.ErrAssetSourceConflict)
	}
	if strings.TrimSpace(body.Query) == "" {
		body.Query = saved.Query
	}
	if len(body.Fields) == 0 {
		body.Fields = splitCSV(saved.Fields)
	}
	if (body.Size == 0 || body.Size == 100) && saved.PageSize > 0 {
		body.Size = saved.PageSize
	}
	if !body.Full {
		body.Full = saved.Full
	}
	if body.CompanyID == 0 && saved.CompanyID != nil {
		body.CompanyID = *saved.CompanyID
	}
	return nil
}

// POST /api/asset-sources/fofa/sync
// Fetches several result pages into one run and optionally imports every row.
// This is the one-click path for operators who do not want to page manually.
func (s *Server) fofaSync(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		fofaSearchBody
		Pages             int  `json:"pages"`
		AutoImport        bool `json:"auto_import"`
		ConfirmAuthorized bool `json:"confirm_authorized"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.Page == 0 {
		body.Page = 1
	}
	if body.Size == 0 {
		body.Size = 200
	}
	if body.Pages == 0 {
		body.Pages = 1
	}
	if body.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required for FOFA sync")
		return
	}
	if body.Pages < 1 || body.Pages > 20 {
		writeErr(w, http.StatusBadRequest, "pages must be between 1 and 20")
		return
	}
	if body.Page < 1 || body.Page > 100 {
		writeErr(w, http.StatusBadRequest, "page must be between 1 and 100")
		return
	}
	if body.Size < 1 || body.Size > 200 {
		writeErr(w, http.StatusBadRequest, "size must be between 1 and 200")
		return
	}
	if body.AutoImport && !body.ConfirmAuthorized {
		writeErr(w, http.StatusBadRequest, "operator authorization confirmation is required for auto import")
		return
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
	if err := s.applySavedFofaQuery(store, &body.fofaSearchBody); err != nil {
		writeAssetSourceErr(w, err)
		return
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
	if err != nil || key == "" {
		if err == nil {
			err = fmt.Errorf("FOFA API key is not configured")
		}
		_ = store.FailRun(run.ID, err)
		run, _ = store.GetRun(run.ID)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "run": run})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	client := fofa.Client{BaseURL: baseURL, Email: email, APIKey: key}

	const maxSyncRows = 5000
	var (
		all       []fofa.Item
		rawPages  [][]byte
		dropped   []string
		effective []string
		total     int
		consumed  float64
		fetched   int
		truncated bool
	)
	seen := map[string]bool{}
	for offset := 0; offset < body.Pages; offset++ {
		page := body.Page + offset
		if page > 100 {
			truncated = true
			break
		}
		if offset > 0 {
			if err := sleepBetweenFofaPages(ctx); err != nil {
				_ = store.FailRun(run.ID, err)
				writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": err.Error(), "run": run})
				return
			}
		}
		result, err := client.Search(ctx, body.Query, body.Fields, page, body.Size, body.Full)
		if err != nil {
			_ = store.FailRun(run.ID, err)
			run, _ = store.GetRun(run.ID)
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "run": run})
			return
		}
		fetched++
		if offset == 0 {
			effective = result.Fields
			dropped = result.DroppedFields
			if len(effective) > 0 {
				body.Fields = append([]string(nil), effective...)
			}
		}
		total = result.Total
		consumed += result.ConsumedFPoint
		rawPages = append(rawPages, result.Raw)
		for _, item := range result.Items {
			if item.ExternalID != "" {
				if seen[item.ExternalID] {
					continue
				}
				seen[item.ExternalID] = true
			}
			all = append(all, item)
		}
		if len(result.Items) < body.Size || len(all) >= maxSyncRows {
			if len(all) >= maxSyncRows && offset+1 < body.Pages {
				truncated = true
			}
			break
		}
	}
	if len(effective) > 0 {
		_ = store.UpdateRunFields(run.ID, effective)
	}
	rawURI := ""
	if raw := joinFofaRawPages(rawPages); len(raw) > 0 {
		if saved, saveErr := s.saveFofaRaw(run.ID, raw); saveErr == nil {
			rawURI = saved
		}
	}
	if err := store.InsertRunItemsFrom(run.ID, 0, all); err != nil {
		_ = store.FailRun(run.ID, err)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := store.FinishRun(run.ID, total, len(all), consumed, rawURI); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var importResult *db.ImportAssetSourceRunResult
	if body.AutoImport && len(all) > 0 {
		importResult, err = store.ImportRun(db.ImportAssetSourceRunReq{
			RunID: run.ID, CompanyID: body.CompanyID, ConfirmAuthorized: true,
			CreatedBy: s.approver(r),
		})
		if err != nil {
			writeAssetSourceErr(w, err)
			return
		}
	}
	run, err = store.GetRun(run.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items, stored, err := store.ListRunItems(run.ID, 200, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run": run, "items": items, "count": len(items), "stored": stored,
		"total": total, "pages_fetched": fetched, "truncated": truncated,
		"fields": effective, "dropped_fields": dropped,
		"import": importResult,
	})
}

func sleepBetweenFofaPages(ctx context.Context) error {
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func joinFofaRawPages(pages [][]byte) []byte {
	if len(pages) == 0 {
		return nil
	}
	if len(pages) == 1 {
		return pages[0]
	}
	out := make([]byte, 0, 2+len(pages)*1024)
	out = append(out, '[')
	for i, page := range pages {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, page...)
	}
	out = append(out, ']')
	return out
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

// DELETE /api/asset-sources/fofa/runs/{id}
func (s *Server) deleteFofaRun(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA run id")
	if !ok {
		return
	}
	if err := store.DeleteRun(id); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// DELETE /api/asset-sources/fofa/runs?company_id=N clears preview history for
// one company, or every company when the parameter is omitted.
func (s *Server) clearFofaRuns(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	companyID, err := optionalPositiveInt64(r.URL.Query(), "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	deleted, err := store.DeleteRuns(companyID)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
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
