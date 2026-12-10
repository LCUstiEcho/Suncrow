package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// enrichAssets queues DNS/HTTP completion for the given assets. It resolves the
// domain (or the URL host when the asset has no domain field) and probes HTTP
// URLs. HTTP probes require a linked task so they run under that task's
// target-gate scope; DNS still runs for URL assets without a task.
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
	if s.m == nil || s.m.PG() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	assets, err := s.m.Assets().GetByIDs(req.IDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	queued, skipped, dropped, err := s.queueAssetEnrichment(assets)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued, "skipped": skipped, "dropped": dropped})
}

// queueAssetEnrichment applies the same DNS/HTTP/identity queue rules used by
// both the per-asset retry button and the historical backfill endpoint.
func (s *Server) queueAssetEnrichment(assets []*db.Asset) (queued, skipped, dropped []string, err error) {
	completion := s.m.PG().Completion()
	ids := make([]int64, 0, len(assets))
	for _, asset := range assets {
		ids = append(ids, asset.ID)
	}
	states, err := completion.States(ids)
	if err != nil {
		return nil, nil, nil, err
	}
	queued = make([]string, 0, len(assets))
	skipped = make([]string, 0)
	dropped = make([]string, 0)
	for _, asset := range assets {
		assetStates := states[asset.ID]
		domain := strings.TrimSpace(asset.Domain)
		if domain == "" {
			domain = strings.TrimSpace(asset.RootDomain)
		}
		if domain == "" && strings.TrimSpace(asset.URL) != "" {
			if u, err := url.Parse(strings.TrimSpace(asset.URL)); err == nil {
				domain = u.Hostname()
			}
		}
		if domain != "" {
			if completionActive(assetStates[db.CompletionKindDNS]) {
				skipped = append(skipped, "dns:"+strconv.FormatInt(asset.ID, 10))
			} else if err := completion.Reset(db.CompletionKindDNS, asset.ID); err != nil {
				dropped = append(dropped, "dns:"+strconv.FormatInt(asset.ID, 10))
			} else if s.m.Enrich().ResolveDomainForce(asset.ID, domain) {
				queued = append(queued, "dns:"+strconv.FormatInt(asset.ID, 10))
			} else {
				dropped = append(dropped, "dns:"+strconv.FormatInt(asset.ID, 10))
				_ = completion.MarkFailed(db.CompletionKindDNS, asset.ID, "queue_full")
			}
		}
		if asset.Type == "root_domain" && domain != "" {
			if completionActive(assetStates[db.CompletionKindDiscovery]) {
				skipped = append(skipped, "discovery:"+strconv.FormatInt(asset.ID, 10))
			} else if err := completion.Reset(db.CompletionKindDiscovery, asset.ID); err != nil {
				dropped = append(dropped, "discovery:"+strconv.FormatInt(asset.ID, 10))
			} else if s.m.Enrich().DiscoverRootForce(asset.ID, domain) {
				queued = append(queued, "discovery:"+strconv.FormatInt(asset.ID, 10))
			} else {
				dropped = append(dropped, "discovery:"+strconv.FormatInt(asset.ID, 10))
				_ = completion.MarkFailed(db.CompletionKindDiscovery, asset.ID, "queue_full")
			}
		}
		identityValue := ""
		switch asset.Type {
		case "ip":
			identityValue = strings.TrimSpace(asset.IP)
		case "root_domain":
			identityValue = strings.TrimSpace(asset.Domain)
		case "subdomain":
			identityValue = strings.TrimSpace(asset.RootDomain)
			if identityValue == "" {
				identityValue = strings.TrimSpace(asset.Domain)
			}
		}
		if identityValue != "" {
			if completionActive(assetStates[db.CompletionKindIdentity]) {
				skipped = append(skipped, "identity:"+strconv.FormatInt(asset.ID, 10))
			} else if err := completion.Reset(db.CompletionKindIdentity, asset.ID); err != nil {
				dropped = append(dropped, "identity:"+strconv.FormatInt(asset.ID, 10))
			} else if s.m.Enrich().ResolveIdentityForce(asset.ID, identityValue) {
				queued = append(queued, "identity:"+strconv.FormatInt(asset.ID, 10))
			} else {
				dropped = append(dropped, "identity:"+strconv.FormatInt(asset.ID, 10))
				_ = completion.MarkFailed(db.CompletionKindIdentity, asset.ID, "queue_full")
			}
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
			// Persist the reason so the drawer explains why a manual retry did
			// not queue an HTTP probe instead of leaving the lane pending.
			_ = completion.MarkSkipped(db.CompletionKindHTTP, asset.ID, "no_task")
			continue
		}
		if completionActive(assetStates[db.CompletionKindHTTP]) {
			skipped = append(skipped, "http:"+strconv.FormatInt(asset.ID, 10))
			continue
		}
		if err := completion.Reset(db.CompletionKindHTTP, asset.ID); err != nil {
			dropped = append(dropped, "http:"+strconv.FormatInt(asset.ID, 10))
			continue
		}
		// The probe runs on the enrichment worker after this response returns,
		// so it must not inherit the request context. The client's own timeout
		// bounds the detached probe. assetProbeContext carries both the target
		// gate scope and the task's sandbox egress allowlist.
		ctx := s.assetProbeContext(task)
		if s.m.Enrich().ProbeSiteForce(ctx, asset.ID, asset.URL) {
			queued = append(queued, "http:"+strconv.FormatInt(asset.ID, 10))
		} else {
			dropped = append(dropped, "http:"+strconv.FormatInt(asset.ID, 10))
			_ = completion.MarkFailed(db.CompletionKindHTTP, asset.ID, "queue_full")
		}
	}
	return queued, skipped, dropped, nil
}

func completionActive(row db.CompletionRow) bool {
	if row.State != db.CompletionQueued && row.State != db.CompletionRunning {
		return false
	}
	return row.LastAttemptAt != nil && time.Since(*row.LastAttemptAt) <= assetCompletionStaleAfter
}
