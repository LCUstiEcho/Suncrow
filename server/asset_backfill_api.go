package server

import (
	"net/http"
	"time"
)

const assetCollectionBackfillCooldown = 7 * 24 * time.Hour

// POST /api/assets/collection-backfill
//
// Historical assets were enriched by the summary-only collector before 0075.
// Re-opening those lanes writes the structured DNS/HTTP/service/identity rows
// the Agent now reads. Candidate selection is bounded and cooled down so a
// repeated click cannot turn into a target-probing loop.
func (s *Server) backfillAssetCollection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CompanyID int64 `json:"company_id"`
		Limit     int   `json:"limit"`
		DryRun    bool  `json:"dry_run"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Limit <= 0 || req.Limit > 500 {
		req.Limit = 200
	}
	if s.m == nil || s.m.PG() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	dns, httpIDs, identity, discovery, err := s.m.Assets().CollectionBackfillCandidates(
		req.CompanyID, req.Limit, assetCollectionBackfillCooldown,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(dns)+len(httpIDs)+len(identity)+len(discovery))
	add := func(values []int64) {
		for _, id := range values {
			if id > 0 && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	add(dns)
	add(httpIDs)
	add(identity)
	add(discovery)
	if len(ids) > req.Limit {
		ids = ids[:req.Limit]
	}
	counts := map[string]int{
		"dns": len(dns), "http": len(httpIDs), "identity": len(identity),
		"discovery": len(discovery), "assets": len(ids),
	}
	if req.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{
			"dry_run": true,
			"counts":  counts,
			"queued":  []string{},
			"skipped": []string{},
			"dropped": []string{},
		})
		return
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"dry_run": false,
			"counts":  counts,
			"queued":  []string{},
			"skipped": []string{},
			"dropped": []string{},
		})
		return
	}
	assets, err := s.m.Assets().GetByIDs(ids)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	queued, skipped, dropped, err := s.queueAssetEnrichment(assets)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run": false,
		"counts":  counts,
		"queued":  queued,
		"skipped": skipped,
		"dropped": dropped,
	})
}
