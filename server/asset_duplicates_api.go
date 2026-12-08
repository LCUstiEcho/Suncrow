package server

import (
	"net/http"
	"strconv"
)

// listAssetDuplicates is the dry-run view used by the maintenance UI.
func (s *Server) listAssetDuplicates(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	groups, err := s.m.Assets().DuplicateAssetGroups(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "count": len(groups)})
}

// mergeAssetDuplicates consolidates canonical-key collisions. The body's
// dry_run flag defaults to false; dry runs never write.
func (s *Server) mergeAssetDuplicates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	groups, err := s.m.Assets().DuplicateAssetGroups(r.Context(), 500)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"dry_run": true, "groups": groups, "count": len(groups)})
		return
	}
	merged, err := s.m.Assets().MergeDuplicateAssets(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dry_run": false, "merged": merged, "groups": groups})
}
