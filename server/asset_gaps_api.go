package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func assetGapOwnerScopeID(r *http.Request) (int64, int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("owner_scope"))
	if raw == "" {
		if companyRaw := strings.TrimSpace(r.URL.Query().Get("company_id")); companyRaw != "" {
			companyID, err := strconv.ParseInt(companyRaw, 10, 64)
			if err != nil || companyID <= 0 {
				return 0, 0, db.ErrAssetGapInvalid
			}
			return companyID, 0, nil
		}
		return 0, 0, nil
	}
	if strings.HasPrefix(raw, "company:") {
		companyID, err := strconv.ParseInt(strings.TrimPrefix(raw, "company:"), 10, 64)
		if err != nil || companyID <= 0 {
			return 0, 0, db.ErrAssetGapInvalid
		}
		return companyID, 0, nil
	}
	if raw == "unassigned" {
		return 0, -1, nil
	}
	return 0, 0, db.ErrAssetGapInvalid
}

func writeAssetGapError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrAssetGapNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrAssetGapInvalid), errors.Is(err, db.ErrAssetGapInvalidPlane),
		errors.Is(err, db.ErrAssetGapInvalidReason), errors.Is(err, db.ErrAssetGapInvalidStatus),
		errors.Is(err, db.ErrAssetGapSnoozeTooLong), errors.Is(err, db.ErrAssetGapSnoozeInPast):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// GET /api/assets/gaps
func (s *Server) listAssetCollectionGaps(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, scopeOverride, err := assetGapOwnerScopeID(r)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	filter := db.AssetCollectionGapFilter{
		Plane:        strings.TrimSpace(r.URL.Query().Get("plane")),
		Status:       strings.TrimSpace(r.URL.Query().Get("status")),
		Reason:       strings.TrimSpace(r.URL.Query().Get("reason")),
		GapCode:      strings.TrimSpace(r.URL.Query().Get("gap_code")),
		Suggested:    strings.TrimSpace(r.URL.Query().Get("suggested_action")),
		IncludeClosed: r.URL.Query().Get("include_closed") == "1",
	}
	if companyID > 0 {
		scope, scopeErr := s.m.pg.AssetPlanes().ResolveOwnerScope("", companyID, false)
		if errors.Is(scopeErr, db.ErrAssetOwnerScopeNotFound) {
			filter.OwnerScopeID = -1
		} else if scopeErr != nil {
			writeAssetGapError(w, scopeErr)
			return
		} else {
			filter.OwnerScopeID = scope.ID
		}
	} else if scopeOverride == -1 {
		scope, scopeErr := s.m.pg.AssetPlanes().ResolveOwnerScope("unassigned", 0, false)
		if errors.Is(scopeErr, db.ErrAssetOwnerScopeNotFound) {
			filter.OwnerScopeID = -1
		} else if scopeErr != nil {
			writeAssetGapError(w, scopeErr)
			return
		} else {
			filter.OwnerScopeID = scope.ID
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("ref_id")); raw != "" {
		refID, convErr := strconv.ParseInt(raw, 10, 64)
		if convErr != nil || refID <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid ref_id")
			return
		}
		filter.AssetRefID = refID
	}
	filter.Limit = findingPaginationParam(r.URL.Query().Get("limit"), 50, 200)
	filter.Offset = findingPaginationParam(r.URL.Query().Get("offset"), 0, 0)
	if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset")); rawOffset != "" {
		if parsed, convErr := strconv.Atoi(rawOffset); convErr == nil && parsed >= 0 {
			filter.Offset = parsed
		}
	}
	page, err := s.m.pg.CollectionGaps().List(r.Context(), filter)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// POST /api/assets/gaps/refresh
func (s *Server) refreshAssetCollectionGaps(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, scopeOverride, err := assetGapOwnerScopeID(r)
	if err != nil || scopeOverride == -1 {
		writeAssetGapError(w, db.ErrAssetGapInvalid)
		return
	}
	results, err := s.m.pg.CollectionGaps().Refresh(r.Context(), companyID, strings.TrimSpace(r.URL.Query().Get("plane")))
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"planes": results})
}

// PATCH /api/assets/gaps/{id}
func (s *Server) updateAssetCollectionGap(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeAssetGapError(w, db.ErrAssetGapInvalid)
		return
	}
	var body struct {
		Action       string `json:"action"`
		Reason       string `json:"reason"`
		SnoozedUntil string `json:"snoozed_until"`
	}
	if !decodeProxyBody(w, r, &body) {
		return
	}
	switch strings.TrimSpace(body.Action) {
	case "snooze":
		until, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(body.SnoozedUntil))
		if parseErr != nil {
			writeAssetGapError(w, db.ErrAssetGapInvalid)
			return
		}
		item, updateErr := s.m.pg.CollectionGaps().Snooze(r.Context(), id, db.AssetGapSnoozeInput{
			Reason: body.Reason, SnoozedUntil: until,
		})
		if updateErr != nil {
			writeAssetGapError(w, updateErr)
			return
		}
		writeJSON(w, http.StatusOK, item)
	case "reopen":
		item, updateErr := s.m.pg.CollectionGaps().Reopen(r.Context(), id)
		if updateErr != nil {
			writeAssetGapError(w, updateErr)
			return
		}
		writeJSON(w, http.StatusOK, item)
	default:
		writeAssetGapError(w, db.ErrAssetGapInvalid)
	}
}
