package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/hunter"
)

// GET /api/asset-sources/hunter/status
func (s *Server) hunterStatus(w http.ResponseWriter, _ *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	cfg, err := store.GetConfig(db.AssetSourceHunterKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// PUT /api/asset-sources/hunter/config
func (s *Server) hunterConfig(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		Enabled bool   `json:"enabled"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	current, err := store.GetConfig(db.AssetSourceHunterKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	cfg, err := store.SaveConfig(db.AssetSourceHunterKey, db.AssetSourceConfigInput{
		Enabled:         body.Enabled,
		BaseURL:         body.BaseURL,
		APIKey:          body.APIKey,
		CacheEnabled:    current.CacheEnabled,
		CacheTTLSeconds: current.CacheTTLSeconds,
		UpdatedBy:       s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// POST /api/asset-sources/hunter/test
func (s *Server) hunterTest(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	_, key, base, err := store.Credentials(db.AssetSourceHunterKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := hunter.Client{BaseURL: base, APIKey: key, MinInterval: time.Second, NoCache: true}
	result, err := client.Search(ctx, `ip="1.1.1.1"`, 1, 1)
	if err != nil {
		_ = store.SetTestResult(db.AssetSourceHunterKey, false, err.Error(), nil)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = store.SetTestResult(db.AssetSourceHunterKey, true, "", map[string]any{"total": result.Total})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "total": result.Total})
}

// POST /api/asset-sources/hunter/search
//
// Runs one Hunter query page, stores the rows as a preview batch and, when the
// operator asked for it, imports the batch into the selected company. This
// mirrors the FOFA preview/import contract so the same provenance rules apply.
func (s *Server) hunterSearch(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		CompanyID         int64  `json:"company_id"`
		Query             string `json:"query"`
		Page              int    `json:"page"`
		Size              int    `json:"size"`
		Import            bool   `json:"import"`
		ConfirmAuthorized bool   `json:"confirm_authorized"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required")
		return
	}
	if body.Page <= 0 {
		body.Page = 1
	}
	if body.Size <= 0 {
		body.Size = 50
	}
	if body.Size > 100 {
		body.Size = 100
	}
	_, key, base, err := store.Credentials(db.AssetSourceHunterKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	client := hunter.Client{BaseURL: base, APIKey: key, MinInterval: time.Second}
	result, err := client.Search(ctx, body.Query, body.Page, body.Size)
	if err != nil {
		if errors.Is(err, hunter.ErrMissingAPIKey) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	run, err := store.CreateRun(db.CreateAssetSourceRunReq{
		Source:    db.AssetSourceHunterKey,
		CompanyID: body.CompanyID,
		Query:     body.Query,
		Page:      body.Page,
		Size:      body.Size,
		CreatedBy: s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	if err := store.InsertRunItems(run.ID, result.Items); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := store.FinishRunWithStats(run.ID, result.Total, len(result.Items), 0, "", 1, 0); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items, stored, err := store.ListRunItems(run.ID, body.Size, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var importResult *db.ImportAssetSourceRunResult
	if body.Import {
		if !body.ConfirmAuthorized {
			writeErr(w, http.StatusBadRequest, "operator authorization confirmation is required for import")
			return
		}
		importResult, err = store.ImportRun(db.ImportAssetSourceRunReq{
			RunID: run.ID, CompanyID: body.CompanyID, ConfirmAuthorized: true, CreatedBy: s.approver(r),
		})
		if err != nil {
			writeAssetSourceErr(w, err)
			return
		}
	}
	run, _ = store.GetRun(run.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"run": run, "items": items, "stored": stored, "total": result.Total, "import": importResult,
	})
}
