package server

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
)

const assetBatchMaxItems = 100

type assetBatchItemResult struct {
	RefID            int64  `json:"ref_id,omitempty"`
	AssetID          int64  `json:"asset_id,omitempty"`
	OK               bool   `json:"ok"`
	DroppedRelations int64  `json:"dropped_relations,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	Error            string `json:"error,omitempty"`
}

func parseBatchIDs(raw []int64) ([]int64, string) {
	seen := make(map[int64]bool, len(raw))
	ids := make([]int64, 0, len(raw))
	for _, id := range raw {
		if id <= 0 {
			return nil, "invalid_ids"
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, "ids_required"
	}
	if len(ids) > assetBatchMaxItems {
		return nil, "too_many_items"
	}
	return ids, ""
}

func validateTagEdits(add, remove []string) ([]string, []string, string) {
	cleanAdd := make([]string, 0, len(add))
	for _, raw := range add {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > db.AssetTagMaxRunes {
			return nil, nil, "invalid_tags"
		}
		cleanAdd = append(cleanAdd, tag)
	}
	cleanRemove := make([]string, 0, len(remove))
	for _, raw := range remove {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		cleanRemove = append(cleanRemove, tag)
	}
	if len(cleanAdd) > assetBatchMaxItems || len(cleanRemove) > assetBatchMaxItems {
		return nil, nil, "too_many_items"
	}
	if len(cleanAdd) == 0 && len(cleanRemove) == 0 {
		return nil, nil, "tags_required"
	}
	return cleanAdd, cleanRemove, ""
}

// POST /api/asset-planes/{plane}/items/batch/tags
func (s *Server) updateAssetPlaneTagsBatch(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	current, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		RefIDs []int64  `json:"ref_ids"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	ids, code := parseBatchIDs(req.RefIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	add, remove, tagCode := validateTagEdits(req.Add, req.Remove)
	if tagCode != "" {
		writeErr(w, http.StatusBadRequest, tagCode)
		return
	}
	actor := s.approver(r)
	results := make([]assetBatchItemResult, 0, len(ids))
	succeeded, failed := 0, 0
	for _, refID := range ids {
		_, err := store.ChangeRefTags(plane, current, refID, add, remove, actor)
		if err != nil {
			itemCode, message := "failed", sanitizeAssetPlaneError(err.Error(), nil)
			switch {
			case errors.Is(err, db.ErrAssetPlaneNotFound):
				itemCode, message = "not_found", "asset not found"
			case errors.Is(err, db.ErrInvalidAssetTags):
				itemCode, message = "invalid_tags", "invalid_tags"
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

// POST /api/assets/batch/tags
func (s *Server) updateAssetTagsBatch(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	store := s.assetPlaneStore()
	if as == nil || store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		AssetIDs []int64  `json:"asset_ids"`
		Add      []string `json:"add"`
		Remove   []string `json:"remove"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	ids, code := parseBatchIDs(req.AssetIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	add, remove, tagCode := validateTagEdits(req.Add, req.Remove)
	if tagCode != "" {
		writeErr(w, http.StatusBadRequest, tagCode)
		return
	}
	principal := s.requestPrincipal(r)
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
		current, err := store.OwnerScopeByID(scopeID)
		if err != nil {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "failed", Error: "scope lookup failed"})
			failed++
			continue
		}
		if !authorizeAssetPlaneScope(principal, current) {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "forbidden", Error: "Forbidden"})
			failed++
			continue
		}
		_, err = as.ChangeAssetTags(assetID, add, remove, actor)
		if err != nil {
			itemCode, message := "failed", "failed to update tags"
			switch {
			case errors.Is(err, db.ErrAssetNotFound):
				itemCode, message = "not_found", "asset not found"
			case errors.Is(err, db.ErrInvalidAssetTags):
				itemCode, message = "invalid_tags", "invalid_tags"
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

// POST /api/assets/batch/owner
func (s *Server) batchReassignExternalOwner(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	store := s.assetPlaneStore()
	cs := s.companyStore()
	if as == nil || store == nil || cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		AssetIDs  []int64 `json:"asset_ids"`
		CompanyID int64   `json:"company_id"`
		Reason    string  `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "reason_required")
		return
	}
	if utf8.RuneCountInString(reason) > 500 {
		writeErr(w, http.StatusBadRequest, "reason_too_long")
		return
	}
	ids, code := parseBatchIDs(req.AssetIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	if req.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	company, err := cs.GetCompany(req.CompanyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	target, err := store.ResolveOwnerScope("", req.CompanyID, false)
	if err != nil || target.Kind != "company" {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	principal := s.requestPrincipal(r)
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
		current, err := store.OwnerScopeByID(scopeID)
		if err != nil {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "failed", Error: "scope lookup failed"})
			failed++
			continue
		}
		if !authorizeAssetPlaneScope(principal, current) {
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: "forbidden", Error: "Forbidden"})
			failed++
			continue
		}
		dropped, err := as.ReassignExternalOwner(assetID, req.CompanyID, target.ID, actor, reason)
		if err != nil {
			itemCode, message := "failed", sanitizeAssetPlaneError(err.Error(), nil)
			if errors.Is(err, db.ErrAssetNotFound) {
				itemCode, message = "not_found", "asset not found"
			}
			results = append(results, assetBatchItemResult{AssetID: assetID, OK: false, ErrorCode: itemCode, Error: message})
			failed++
			continue
		}
		results = append(results, assetBatchItemResult{AssetID: assetID, OK: true, DroppedRelations: dropped})
		succeeded++
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "succeeded": succeeded, "failed": failed})
}

// POST /api/asset-planes/{plane}/items/batch/owner
func (s *Server) batchReassignAssetPlaneOwner(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	cs := s.companyStore()
	if store == nil || cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	current, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		RefIDs    []int64 `json:"ref_ids"`
		CompanyID int64   `json:"company_id"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	ids, code := parseBatchIDs(req.RefIDs)
	if code != "" {
		writeErr(w, http.StatusBadRequest, code)
		return
	}
	if req.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	company, err := cs.GetCompany(req.CompanyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	target, err := store.ResolveOwnerScope("", req.CompanyID, false)
	if err != nil || target.Kind != "company" {
		writeErr(w, http.StatusBadRequest, "invalid_target")
		return
	}
	actor := s.approver(r)
	results := make([]assetBatchItemResult, 0, len(ids))
	succeeded, failed := 0, 0
	for _, refID := range ids {
		_, err := store.ReassignOwner(plane, current, refID, target, actor)
		if err != nil {
			itemCode, message := "failed", sanitizeAssetPlaneError(err.Error(), nil)
			switch {
			case errors.Is(err, db.ErrAssetPlaneNotFound):
				itemCode, message = "not_found", "asset not found"
			case errors.Is(err, db.ErrAssetPlaneOwnerConflict):
				itemCode = "conflict"
			case errors.Is(err, db.ErrAssetOwnerScopeNotFound), errors.Is(err, db.ErrIntranetCompanyRequired), errors.Is(err, db.ErrCloudCompanyRequired):
				itemCode, message = "invalid_target", "invalid_target"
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
