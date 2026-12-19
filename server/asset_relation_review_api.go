package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/db"
)

// POST /api/asset-relations/{id}/review
func (s *Server) reviewAssetRelation(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	relationID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || relationID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid relation id")
		return
	}
	var req struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	scope, err := store.RelationOwnerScope(relationID)
	if errors.Is(err, db.ErrAssetRelationNotFound) {
		writeErr(w, http.StatusNotFound, "asset relation not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), *scope) {
		writeErr(w, http.StatusNotFound, "asset relation not found")
		return
	}
	review, err := store.ReviewRelation(relationID, *scope, req.Decision, req.Reason, s.approver(r))
	switch {
	case errors.Is(err, db.ErrAssetRelationNotFound):
		writeErr(w, http.StatusNotFound, "asset relation not found")
	case errors.Is(err, db.ErrAssetRelationInvalidDecision):
		writeErr(w, http.StatusBadRequest, "invalid_decision")
	case errors.Is(err, db.ErrAssetRelationReviewReasonRequired):
		writeErr(w, http.StatusBadRequest, "review_reason_required")
	case errors.Is(err, db.ErrAssetRelationReviewReasonTooLong):
		writeErr(w, http.StatusBadRequest, "review_reason_too_long")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, review)
	}
}
