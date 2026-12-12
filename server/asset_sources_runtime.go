package server

import (
	"net/http"

	"github.com/LCUstiEcho/suncrow/scan/assetsource"
)

// GET /api/asset-sources/runtime
func (s *Server) assetSourceRuntime(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"sources":       assetsource.Default.SnapshotAll(),
		"cache_entries": assetsource.Default.CacheEntries(),
	})
}
