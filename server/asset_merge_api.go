package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
)

func writeAssetMergeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrAssetPlaneNotFound):
		writeErr(w, http.StatusNotFound, "asset not found")
	case errors.Is(err, db.ErrAssetMergeSameRef):
		writeErr(w, http.StatusBadRequest, "asset_merge_same_ref")
	case errors.Is(err, db.ErrAssetMergeReasonRequired):
		writeErr(w, http.StatusBadRequest, "asset_merge_reason_required")
	case errors.Is(err, db.ErrAssetMergeInvalidChoice):
		writeErr(w, http.StatusBadRequest, "asset_merge_invalid_choice")
	case errors.Is(err, db.ErrAssetMergeSourceMerged):
		writeErr(w, http.StatusConflict, "asset_merge_source_already_merged")
	case errors.Is(err, db.ErrAssetMergeCycle):
		writeErr(w, http.StatusConflict, "asset_merge_target_cycle")
	case errors.Is(err, db.ErrAssetMergeKindMismatch):
		writeErr(w, http.StatusConflict, "asset_merge_kind_mismatch")
	case errors.Is(err, db.ErrAssetMergeScopeMismatch):
		writeErr(w, http.StatusConflict, "asset_merge_scope_mismatch")
	case errors.Is(err, db.ErrAssetMergeObjectConflict):
		writeErr(w, http.StatusConflict, "asset_merge_object_key_conflict")
	case errors.Is(err, db.ErrAssetMergeUnsupportedTable):
		writeErr(w, http.StatusConflict, "asset_merge_unsupported_table")
	case strings.HasPrefix(err.Error(), "invalid asset plane"):
		writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
	default:
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
	}
}

// POST /api/asset-planes/{plane}/merge-preview
func (s *Server) previewAssetPlaneMerge(w http.ResponseWriter, r *http.Request) {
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
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		SourceRefID int64 `json:"source_ref_id"`
		TargetRefID int64 `json:"target_ref_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.SourceRefID <= 0 || req.TargetRefID <= 0 {
		writeErr(w, http.StatusBadRequest, "source_ref_id and target_ref_id must be positive")
		return
	}
	report, err := store.MergePreview(r.Context(), plane, scope, req.SourceRefID, req.TargetRefID)
	if err != nil {
		writeAssetMergeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(report))
}

// POST /api/asset-planes/{plane}/merge
func (s *Server) mergeAssetPlaneRefs(w http.ResponseWriter, r *http.Request) {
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
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		SourceRefID  int64             `json:"source_ref_id"`
		TargetRefID  int64             `json:"target_ref_id"`
		FieldChoices map[string]string `json:"field_choices"`
		Reason       string            `json:"reason"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.SourceRefID <= 0 || req.TargetRefID <= 0 {
		writeErr(w, http.StatusBadRequest, "source_ref_id and target_ref_id must be positive")
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		writeErr(w, http.StatusBadRequest, "asset_merge_reason_required")
		return
	}
	report, err := store.Merge(r.Context(), plane, scope, db.AssetMergeRequest{
		SourceRefID:  req.SourceRefID,
		TargetRefID:  req.TargetRefID,
		FieldChoices: req.FieldChoices,
		Reason:       req.Reason,
		Actor:        s.approver(r),
	})
	if err != nil {
		writeAssetMergeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(report))
}
