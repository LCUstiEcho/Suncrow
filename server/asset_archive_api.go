package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// parseArchivedParam parses the tri-state archived list filter: absent =
// default live view, true = only archived, false = only live.
func parseArchivedParam(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return nil, nil
	case "true", "1":
		v := true
		return &v, nil
	case "false", "0":
		v := false
		return &v, nil
	default:
		return nil, errors.New("invalid_archived")
	}
}

func parseArchiveRequestFlag(v *bool) (bool, bool) {
	if v == nil {
		return false, false
	}
	return *v, true
}

func parseSuggestionLimit(raw string) int {
	limit, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

// PATCH /api/asset-planes/{plane}/items/{refId}/archive
func (s *Server) archiveAssetPlaneItem(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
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
	var req struct {
		Archived *bool  `json:"archived"`
		Reason   string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	archived, ok := parseArchiveRequestFlag(req.Archived)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_archived")
		return
	}
	reason, err := db.ValidateArchiveReason(archived, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := store.SetArchived(plane, scope, refID, archived, s.approver(r), reason); err != nil {
		switch {
		case errors.Is(err, db.ErrAssetPlaneNotFound):
			writeErr(w, http.StatusNotFound, "asset not found")
		default:
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	detail, err := store.Detail(plane, scope, refID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	writeJSON(w, http.StatusOK, redactAssetPlaneDetail(detail))
}

// POST /api/asset-planes/{plane}/items/batch/archive
func (s *Server) batchArchiveAssetPlaneItems(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		RefIDs   []int64 `json:"ref_ids"`
		Archived *bool   `json:"archived"`
		Reason   string  `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	archived, ok := parseArchiveRequestFlag(req.Archived)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_archived")
		return
	}
	reason, err := db.ValidateArchiveReason(archived, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ids, code := parseBatchIDs(req.RefIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	actor := s.approver(r)
	results := make([]assetBatchItemResult, 0, len(ids))
	succeeded, failed := 0, 0
	for _, refID := range ids {
		if err := store.SetArchived(plane, scope, refID, archived, actor, reason); err != nil {
			itemCode, message := "failed", sanitizeAssetPlaneError(err.Error(), nil)
			if errors.Is(err, db.ErrAssetPlaneNotFound) {
				itemCode, message = "not_found", "asset not found"
			}
			results = append(results, assetBatchItemResult{RefID: refID, OK: false, ErrorCode: itemCode, Error: message})
			failed++
			continue
		}
		results = append(results, assetBatchItemResult{RefID: refID, OK: true})
		succeeded++
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "succeeded": succeeded, "failed": failed})
}

func (s *Server) externalArchiveTarget(w http.ResponseWriter, r *http.Request, assetID int64) (db.AssetOwnerScope, bool) {
	as := s.assetStore()
	store := s.assetPlaneStore()
	scopeID, found, err := as.ExternalAssetScopeID(assetID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "scope lookup failed")
		return db.AssetOwnerScope{}, false
	}
	if !found {
		writeErr(w, http.StatusNotFound, "asset not found")
		return db.AssetOwnerScope{}, false
	}
	current, err := store.OwnerScopeByID(scopeID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "scope lookup failed")
		return db.AssetOwnerScope{}, false
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), current) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return db.AssetOwnerScope{}, false
	}
	return current, true
}

// PATCH /api/assets/{id}/archive
func (s *Server) archiveExternalAsset(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil || s.assetPlaneStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	assetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || assetID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	var req struct {
		Archived *bool  `json:"archived"`
		Reason   string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	archived, ok := parseArchiveRequestFlag(req.Archived)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_archived")
		return
	}
	reason, err := db.ValidateArchiveReason(archived, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := s.externalArchiveTarget(w, r, assetID); !ok {
		return
	}
	if err := as.SetExternalArchived(assetID, archived, s.approver(r), reason); err != nil {
		if errors.Is(err, db.ErrAssetNotFound) {
			writeErr(w, http.StatusNotFound, "asset not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "asset_id": assetID, "archived": archived})
}

// POST /api/assets/batch/archive
func (s *Server) batchArchiveExternalAssets(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil || s.assetPlaneStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		AssetIDs []int64 `json:"asset_ids"`
		Archived *bool   `json:"archived"`
		Reason   string  `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	archived, ok := parseArchiveRequestFlag(req.Archived)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_archived")
		return
	}
	reason, err := db.ValidateArchiveReason(archived, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ids, code := parseBatchIDs(req.AssetIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	actor := s.approver(r)
	results := make([]assetBatchItemResult, 0, len(ids))
	succeeded, failed := 0, 0
	for _, assetID := range ids {
		scopeID, found, err := as.ExternalAssetScopeID(assetID)
		if err != nil {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "failed", Error: "scope lookup failed"})
			failed++
			continue
		}
		if !found {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "not_found", Error: "asset not found"})
			failed++
			continue
		}
		current, err := s.assetPlaneStore().OwnerScopeByID(scopeID)
		if err != nil {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "failed", Error: "scope lookup failed"})
			failed++
			continue
		}
		if !authorizeAssetPlaneScope(s.requestPrincipal(r), current) {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "forbidden", Error: "Forbidden"})
			failed++
			continue
		}
		if err := as.SetExternalArchived(assetID, archived, actor, reason); err != nil {
			itemCode, message := "failed", err.Error()
			if errors.Is(err, db.ErrAssetNotFound) {
				itemCode, message = "not_found", "asset not found"
			}
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: itemCode, Error: message})
			failed++
			continue
		}
		results = append(results, assetBatchItemResult{AssetID: assetID, OK: true})
		succeeded++
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "succeeded": succeeded, "failed": failed})
}

// GET /api/asset-planes/{plane}/owner-suggestions
func (s *Server) assetPlaneOwnerSuggestions(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	unassigned, err := store.UnassignedScope()
	if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []db.AssetOwnerSuggestion{}, "count": 0})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), unassigned) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	items, err := store.OwnerSuggestions(plane, parseSuggestionLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

// GET /api/assets/owner-suggestions
func (s *Server) externalOwnerSuggestions(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	store := s.assetPlaneStore()
	if as == nil || store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	unassigned, err := store.UnassignedScope()
	if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []db.AssetOwnerSuggestion{}, "count": 0})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), unassigned) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	items, err := as.OwnerSuggestions(parseSuggestionLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

// GET /api/asset-planes/{plane}/archive-suggestions
func (s *Server) assetPlaneArchiveSuggestions(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	out, err := store.ArchiveSuggestions(plane, scope, parseSuggestionLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/assets/archive-suggestions
func (s *Server) externalArchiveSuggestions(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	out, err := as.ArchiveSuggestions(scope, parseSuggestionLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
