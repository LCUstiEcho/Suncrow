package server

import (
	"context"
	"database/sql"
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
	case errors.Is(err, db.ErrAssetGapRefreshBusy):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrAssetGapInvalid), errors.Is(err, db.ErrAssetGapInvalidPlane),
		errors.Is(err, db.ErrAssetGapInvalidReason), errors.Is(err, db.ErrAssetGapInvalidStatus),
		errors.Is(err, db.ErrAssetGapSnoozeTooLong), errors.Is(err, db.ErrAssetGapSnoozeInPast):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// GET /api/asset-gaps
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
		Plane:         strings.TrimSpace(r.URL.Query().Get("plane")),
		Status:        strings.TrimSpace(r.URL.Query().Get("status")),
		Reason:        strings.TrimSpace(r.URL.Query().Get("reason")),
		GapCode:       strings.TrimSpace(r.URL.Query().Get("gap_code")),
		Suggested:     strings.TrimSpace(r.URL.Query().Get("suggested_action")),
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
			if !authorizeAssetPlaneScope(s.requestPrincipal(r), scope) {
				writeErr(w, http.StatusForbidden, "Forbidden")
				return
			}
			filter.OwnerScopeID = scope.ID
		}
	} else if !authorizeAssetPlaneScope(s.requestPrincipal(r), db.AssetOwnerScope{Kind: "unassigned"}) {
		filter.CompanyScopesOnly = true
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

// POST /api/asset-gaps/refresh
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

// PATCH /api/asset-gaps/{id}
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

// POST /api/asset-gaps/{id}/execute runs the bounded collection path already
// used by the Assets page. It never bypasses the company's current legal
// authorization window; gaps that need a human decision stay navigational.
func (s *Server) executeAssetCollectionGap(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeAssetGapError(w, db.ErrAssetGapInvalid)
		return
	}
	gap, err := s.m.pg.CollectionGaps().Get(r.Context(), id)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	switch gap.SuggestedAction {
	case "complete", "rescan", "resync":
	default:
		writeErr(w, http.StatusConflict, "this gap requires a human decision and has no automatic collection action")
		return
	}
	var companyID int64
	if err := s.m.pg.QueryRowContext(r.Context(), `
SELECT COALESCE(company_id, 0) FROM asset_owner_scopes WHERE id=$1`, gap.OwnerScopeID).Scan(&companyID); err != nil {
		writeAssetGapError(w, err)
		return
	}
	if companyID <= 0 {
		writeErr(w, http.StatusPreconditionFailed, "assign the asset to a company before running collection")
		return
	}
	authorized, err := s.m.pg.Authorizations().Active(r.Context(), companyID)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	if !authorized {
		writeErr(w, http.StatusPreconditionFailed, "a current company authorization window is required before collection")
		return
	}
	updated, err := s.m.pg.CollectionGaps().RecordAttempt(r.Context(), gap.ID)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	if gap.Plane == db.AssetPlaneExternal {
		s.executeExternalAssetGap(w, r.Context(), updated)
		return
	}
	s.executePlaneSourceGap(w, r.Context(), updated, companyID)
}

func (s *Server) executeExternalAssetGap(w http.ResponseWriter, ctx context.Context, gap *db.AssetCollectionGap) {
	if gap.AssetRefID == nil {
		writeErr(w, http.StatusBadRequest, "the external gap is not linked to one asset")
		return
	}
	var localID sql.NullInt64
	if err := s.m.pg.QueryRowContext(ctx, `
SELECT local_id FROM asset_refs
WHERE id=$1 AND plane='external' AND archived_at IS NULL AND merged_into_ref_id IS NULL`,
		*gap.AssetRefID).Scan(&localID); err != nil {
		if errors.Is(err, sql.ErrNoRows) || !localID.Valid {
			writeErr(w, http.StatusConflict, "the asset is archived, merged, or has no external collection target")
			return
		}
		writeAssetGapError(w, err)
		return
	}
	assets, err := s.m.Assets().GetByIDs([]int64{localID.Int64})
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	queued, skipped, dropped, err := s.queueAssetEnrichment(assets)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"action": "external_enrichment", "queued": queued, "skipped": skipped,
		"dropped": dropped, "gap": gap,
	})
}

func (s *Server) executePlaneSourceGap(w http.ResponseWriter, ctx context.Context, gap *db.AssetCollectionGap, companyID int64) {
	if gap.SourceID == nil {
		writeErr(w, http.StatusConflict, "the gap is not linked to one configured source")
		return
	}
	store := s.m.pg.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		writeAssetGapError(w, err)
		return
	}
	session, err := store.BeginSourceSync(scope, gap.Plane, *gap.SourceID, "manual")
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	result, err := s.executeAssetPlaneSync(ctx, store, session, "manual")
	if err != nil {
		writeErr(w, http.StatusBadGateway, sanitizeAssetPlaneError(err.Error(), session.Runtime.Credentials))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"action": "plane_source_sync", "result": result, "gap": gap,
	})
}
