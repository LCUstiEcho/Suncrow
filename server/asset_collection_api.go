package server

import (
	"net/http"
	"strconv"
)

// GET /api/assets/{id}/collection
//
// Returns the structured collection context for one asset: DNS records,
// certificates, latest HTTP observation, port-level services, ASN/RDAP
// identities and relationships. The asset row itself stays the compact
// current-state summary.
func (s *Server) assetCollectionDetail(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	assets, err := as.GetByIDs([]int64{id})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(assets) == 0 {
		writeErr(w, http.StatusNotFound, "asset not found")
		return
	}
	collection, err := as.GetAssetCollection(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"asset": assets[0], "collection": collection})
}
