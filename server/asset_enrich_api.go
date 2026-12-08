package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/intercept"
)

// enrichAssets queues DNS/HTTP completion for the given assets. HTTP probes
// require a linked task so they run under that task's target-gate scope; assets
// without a task still get DNS enrichment for their domain.
func (s *Server) enrichAssets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > 200 {
		writeErr(w, http.StatusBadRequest, "ids must contain 1..200 asset ids")
		return
	}
	assets, err := s.m.Assets().GetByIDs(req.IDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	queued := make([]string, 0, len(assets))
	skipped := make([]string, 0)
	for _, asset := range assets {
		domain := strings.TrimSpace(asset.Domain)
		if domain == "" {
			domain = strings.TrimSpace(asset.RootDomain)
		}
		if domain != "" && strings.TrimSpace(asset.URL) == "" {
			s.m.Enrich().ResolveDomain(asset.ID, domain)
			queued = append(queued, "dns:"+strconv.FormatInt(asset.ID, 10))
		}
		if strings.TrimSpace(asset.URL) == "" {
			continue
		}
		var task *Task
		for _, taskID := range asset.TaskIDs {
			if found, ok := s.m.Task(strconv.FormatInt(taskID, 10)); ok {
				task = found
				break
			}
		}
		if task == nil {
			skipped = append(skipped, "http:"+strconv.FormatInt(asset.ID, 10))
			continue
		}
		// The probe runs on the enrichment worker after this response returns,
		// so it must not inherit the request context. The client's own timeout
		// bounds the detached probe.
		ctx := intercept.WithTargetScope(context.Background(), task.targetScope(intercept.DefaultTargetWaitBound))
		s.m.Enrich().ProbeSite(ctx, asset.ID, asset.URL)
		queued = append(queued, "http:"+strconv.FormatInt(asset.ID, 10))
	}
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued, "skipped": skipped})
}
