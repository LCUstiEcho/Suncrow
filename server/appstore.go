package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/appstore"
)

// GET /api/asset-sources/appstore/status
func (s *Server) appStoreStatus(w http.ResponseWriter, _ *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	cfg, err := store.GetConfig(db.AssetSourceAppStoreKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// PUT /api/asset-sources/appstore/config
func (s *Server) appStoreConfig(w http.ResponseWriter, r *http.Request) {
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
	current, err := store.GetConfig(db.AssetSourceAppStoreKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	cfg, err := store.SaveConfig(db.AssetSourceAppStoreKey, db.AssetSourceConfigInput{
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

// POST /api/asset-sources/appstore/test
func (s *Server) appStoreTest(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	_, apiKey, base, err := store.Credentials(db.AssetSourceAppStoreKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	platform := normalizeAppPlatform(r.URL.Query().Get("platform"))
	var apps []appstore.App
	var total int
	if platform == "" || platform == "ios" {
		apps, total, err = (appstore.Client{BaseURL: base}).Search(ctx, "apple", "US", 1)
	} else {
		apps, total, err = appstore.PartnerSearch(ctx, base, apiKey, "test", "CN", platform, 1)
	}
	if err != nil {
		_ = store.SetTestResult(db.AssetSourceAppStoreKey, false, err.Error(), nil)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	info := map[string]any{"total": total, "returned": len(apps)}
	_ = store.SetTestResult(db.AssetSourceAppStoreKey, true, "", info)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "total": total})
}

type appStoreRow struct {
	appstore.App
	ICP            string                     `json:"icp,omitempty"`
	NetworkTargets []db.AppNetworkTargetInput `json:"network_targets,omitempty"`
}

// POST /api/asset-sources/appstore/search
//
// Searches the public App Store index. When import=true the same normalized
// rows are upserted into the selected company; the search is idempotent, so a
// preview followed by an import cannot create duplicate apps.
func (s *Server) appStoreSearch(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		CompanyID         int64  `json:"company_id"`
		Term              string `json:"term"`
		Country           string `json:"country"`
		Platform          string `json:"platform"`
		Limit             int    `json:"limit"`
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
	if body.Import && !body.ConfirmAuthorized {
		writeErr(w, http.StatusBadRequest, "confirm_authorized is required to import apps")
		return
	}
	_, apiKey, base, err := store.Credentials(db.AssetSourceAppStoreKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	platform := normalizeAppPlatform(body.Platform)
	if platform == "" {
		platform = "ios"
	}
	var apps []appstore.App
	var total int
	if platform == "ios" && (strings.TrimSpace(base) == "" || strings.TrimRight(strings.TrimSpace(base), "/") == appstore.DefaultBaseURL) {
		apps, total, err = (appstore.Client{BaseURL: base}).Search(ctx, body.Term, body.Country, body.Limit)
	} else {
		apps, total, err = appstore.PartnerSearch(ctx, base, apiKey, body.Term, body.Country, platform, body.Limit)
	}
	if err != nil {
		if errors.Is(err, appstore.ErrInvalidQuery) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	for i := range apps {
		if strings.TrimSpace(apps[i].Platform) == "" {
			apps[i].Platform = platform
		}
	}
	rows := make([]appStoreRow, 0, len(apps))
	imported, skipped := 0, 0
	if body.Import {
		for _, app := range apps {
			assetID, err := s.assetStore().UpsertApp(db.UpsertAppReq{
				Name:        app.Name,
				BundleID:    app.BundleID,
				Category:    app.Category,
				Description: app.Description,
				CompanyID:   &body.CompanyID,
				Extra:       appExtra(app),
			})
			if err != nil {
				skipped++
				continue
			}
			if err := s.assetStore().RecordAssetProvenance(assetID, db.AssetProvenanceInput{
				SourceKind: db.AssetSourceAppStore,
				SourceRef:  "appstore",
				ExternalID: app.ExternalID,
				Metadata:   map[string]any{"store_url": app.StoreURL, "platform": app.Platform},
			}); err != nil {
				skipped++
				continue
			}
			imported++
		}
	}
	for _, app := range apps {
		rows = append(rows, appStoreRow{App: app})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      rows,
		"total":      total,
		"imported":   imported,
		"skipped":    skipped,
		"company_id": body.CompanyID,
	})
}

// POST /api/asset-sources/appstore/import imports manually supplied app rows
// (Android packages, mini programs, or apps missing from the public index).
func (s *Server) appStoreImport(w http.ResponseWriter, r *http.Request) {
	if s.assetStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "asset store unavailable")
		return
	}
	var body struct {
		CompanyID         int64         `json:"company_id"`
		ConfirmAuthorized bool          `json:"confirm_authorized"`
		Rows              []appStoreRow `json:"rows"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 || len(body.Rows) == 0 {
		writeErr(w, http.StatusBadRequest, "company_id and rows are required")
		return
	}
	if !body.ConfirmAuthorized {
		writeErr(w, http.StatusBadRequest, "confirm_authorized is required to import apps")
		return
	}
	if len(body.Rows) > 500 {
		writeErr(w, http.StatusBadRequest, "at most 500 app rows per import")
		return
	}
	imported, skipped := 0, 0
	mappedTargets := 0
	scanStore := s.scanStore()
	for _, row := range body.Rows {
		row.Platform = normalizeAppPlatform(row.Platform)
		if strings.TrimSpace(row.Name) == "" {
			skipped++
			continue
		}
		assetID, err := s.assetStore().UpsertApp(db.UpsertAppReq{
			Name:        row.Name,
			BundleID:    row.BundleID,
			Category:    row.Category,
			Description: row.Description,
			ICP:         row.ICP,
			CompanyID:   &body.CompanyID,
			Extra:       appExtra(row.App),
		})
		if err != nil {
			skipped++
			continue
		}
		_ = s.assetStore().RecordAssetProvenance(assetID, db.AssetProvenanceInput{
			SourceKind: db.AssetSourceAppStore,
			SourceRef:  "manual-app-import",
			ExternalID: row.ExternalID,
			Metadata:   map[string]any{"platform": row.Platform, "store_url": row.StoreURL},
		})
		if scanStore != nil && len(row.NetworkTargets) > 0 {
			targets, targetErr := scanStore.UpsertAppNetworkTargets(assetID, s.approver(r), row.NetworkTargets)
			if targetErr == nil {
				mappedTargets += len(targets)
			}
		}
		imported++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": imported, "skipped": skipped, "mapped_targets": mappedTargets,
	})
}

func appExtra(app appstore.App) map[string]any {
	extra := map[string]any{
		"platform":    normalizeAppPlatform(app.Platform),
		"developer":   app.Developer,
		"version":     app.Version,
		"icon_url":    app.IconURL,
		"store_url":   app.StoreURL,
		"external_id": app.ExternalID,
	}
	for key, value := range extra {
		if strings.TrimSpace(value.(string)) == "" {
			delete(extra, key)
		}
	}
	return extra
}

func normalizeAppPlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "android":
		return "android"
	case "miniprogram", "mini_program", "wechat":
		return "miniprogram"
	case "harmony", "harmonyos":
		return "harmony"
	case "ios", "apple":
		return "ios"
	}
	return "ios"
}
