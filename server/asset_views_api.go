package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func assetViewPrincipalUserID(r *http.Request) (int64, bool) {
	principal := principalFromContext(r)
	if principal == nil || principal.User == nil || principal.User.ID <= 0 {
		principal = nil
	}
	if principal == nil {
		return 0, false
	}
	return principal.User.ID, true
}

func decodeAssetViewObject(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	var payload map[string]json.RawMessage
	if err := decode(w, r, &payload); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return nil, false
	}
	if payload == nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: object required")
		return nil, false
	}
	return payload, true
}

func decodeAssetViewQueryJSON(raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, db.ErrAssetViewInvalidQuery
	}
	query, ok := value.(map[string]any)
	if !ok || query == nil {
		return nil, db.ErrAssetViewInvalidQuery
	}
	return query, nil
}

func writeAssetViewError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrAssetViewNotFound):
		writeErr(w, http.StatusNotFound, "asset view not found")
	case errors.Is(err, db.ErrAssetViewInvalidPlane):
		writeErr(w, http.StatusBadRequest, "invalid_plane")
	case errors.Is(err, db.ErrAssetViewInvalidName):
		writeErr(w, http.StatusBadRequest, "invalid_name")
	case errors.Is(err, db.ErrAssetViewInvalidQuery):
		writeErr(w, http.StatusBadRequest, "invalid_query_json")
	case errors.Is(err, db.ErrAssetViewNameConflict):
		writeErr(w, http.StatusConflict, "view_name_conflict")
	case errors.Is(err, db.ErrAssetViewLimit):
		writeErr(w, http.StatusBadRequest, "view_limit_reached")
	default:
		writeErr(w, http.StatusInternalServerError, "failed to manage asset view")
	}
}

func parseAssetViewID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) assetViewDB() *db.DB {
	if s.m == nil {
		return nil
	}
	return s.m.pg
}

// GET /api/asset-views?plane=external|intranet|cloud
func (s *Server) listAssetViews(w http.ResponseWriter, r *http.Request) {
	userID, ok := assetViewPrincipalUserID(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("plane")))
	if !validAssetViewPlaneRequest(plane) {
		writeErr(w, http.StatusBadRequest, "invalid_plane")
		return
	}
	store := s.assetViewDB()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	views, err := store.ListAssetSavedViews(userID, plane)
	if err != nil {
		writeAssetViewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views})
}

func validAssetViewPlaneRequest(plane string) bool {
	return plane == db.AssetPlaneExternal || plane == db.AssetPlaneIntranet || plane == db.AssetPlaneCloud
}

// POST /api/asset-views
func (s *Server) createAssetView(w http.ResponseWriter, r *http.Request) {
	userID, ok := assetViewPrincipalUserID(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	payload, ok := decodeAssetViewObject(w, r)
	if !ok {
		return
	}
	for key := range payload {
		switch key {
		case "plane", "name", "query_json", "is_default":
		case "user_id":
			writeErr(w, http.StatusBadRequest, "user_id_not_allowed")
			return
		default:
			writeErr(w, http.StatusBadRequest, "invalid_field")
			return
		}
	}
	var input db.AssetSavedViewInput
	if raw, present := payload["plane"]; present {
		if err := json.Unmarshal(raw, &input.Plane); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_plane")
			return
		}
	}
	input.Plane = strings.ToLower(strings.TrimSpace(input.Plane))
	if !validAssetViewPlaneRequest(input.Plane) {
		writeErr(w, http.StatusBadRequest, "invalid_plane")
		return
	}
	store := s.assetViewDB()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	if raw, present := payload["name"]; present {
		if err := json.Unmarshal(raw, &input.Name); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_name")
			return
		}
	}
	if raw, present := payload["query_json"]; present {
		query, err := decodeAssetViewQueryJSON(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_query_json")
			return
		}
		input.QueryJSON = query
	} else {
		input.QueryJSON = map[string]any{}
	}
	if raw, present := payload["is_default"]; present {
		if err := json.Unmarshal(raw, &input.IsDefault); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_field")
			return
		}
	}
	view, err := store.CreateAssetSavedView(userID, input)
	if err != nil {
		writeAssetViewError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"view": view})
}

// PATCH /api/asset-views/{id}
func (s *Server) updateAssetView(w http.ResponseWriter, r *http.Request) {
	userID, ok := assetViewPrincipalUserID(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	store := s.assetViewDB()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	viewID, ok := parseAssetViewID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid view id")
		return
	}
	payload, ok := decodeAssetViewObject(w, r)
	if !ok {
		return
	}
	var patch db.AssetSavedViewPatch
	provided := 0
	for key, raw := range payload {
		switch key {
		case "name":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_name")
				return
			}
			patch.Name = &value
			provided++
		case "query_json":
			query, err := decodeAssetViewQueryJSON(raw)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_query_json")
				return
			}
			patch.QueryJSON = &query
			provided++
		case "is_default":
			var value bool
			if err := json.Unmarshal(raw, &value); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_field")
				return
			}
			patch.IsDefault = &value
			provided++
		case "plane", "user_id":
			writeErr(w, http.StatusBadRequest, "immutable_field")
			return
		default:
			writeErr(w, http.StatusBadRequest, "invalid_field")
			return
		}
	}
	if provided == 0 {
		writeErr(w, http.StatusBadRequest, "empty_patch")
		return
	}
	view, err := store.UpdateAssetSavedView(userID, viewID, patch)
	if err != nil {
		writeAssetViewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"view": view})
}

// DELETE /api/asset-views/{id}
func (s *Server) deleteAssetView(w http.ResponseWriter, r *http.Request) {
	userID, ok := assetViewPrincipalUserID(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	viewID, ok := parseAssetViewID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid view id")
		return
	}
	store := s.assetViewDB()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	if err := store.DeleteAssetSavedView(userID, viewID); err != nil {
		writeAssetViewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": 1, "id": viewID})
}
