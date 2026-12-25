package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const (
	assetProbeCollectorBatch     = 200
	assetProbeCollectorRetry     = 6 * time.Hour
	assetProbeCollectorCreatedBy = "asset-probe-collector"
)

// collectAssetProbes runs one asset-refresh pass. It is driven by the built-in
// "asset-refresh" maintenance schedule (see server/scan_maintenance.go), which
// controls cadence, enablement and records the returned summary. The pass
// refreshes HTTP status/title/server for assets that still lack them and fills
// favicon hashes for assets that already have a status code.
func (s *Server) collectAssetProbes(placement scanJobPlacement) (int, string, error) {
	store := s.scanStore()
	if store == nil {
		return 0, "", errors.New("database unavailable")
	}
	profileID, err := store.AssetRefreshProfileID()
	if errors.Is(err, db.ErrAssetRefreshProfileUnavailable) {
		return 0, "asset-refresh profile is disabled or unavailable", nil
	}
	if err != nil {
		log.Printf("[asset-probe] profile: %v", err)
		return 0, "", fmt.Errorf("asset-refresh profile: %w", err)
	}
	candidates, err := store.ClaimProbeCandidates(assetProbeCollectorBatch, assetProbeCollectorRetry)
	if err != nil {
		log.Printf("[asset-probe] claim candidates: %v", err)
		return 0, "", fmt.Errorf("claim candidates: %w", err)
	}
	if len(candidates) == 0 {
		return 0, "no assets need a refresh", nil
	}
	jobs := 0
	queuedAssets := 0
	failures := 0
	var firstErr error
	for start := 0; start < len(candidates); {
		companyID := candidates[start].CompanyID
		end := start
		urls := make([]string, 0, assetProbeCollectorBatch)
		assetIDs := make([]int64, 0, assetProbeCollectorBatch)
		seen := map[string]bool{}
		for end < len(candidates) && candidates[end].CompanyID == companyID {
			item := candidates[end]
			if !seen[item.URL] {
				seen[item.URL] = true
				urls = append(urls, item.URL)
				assetIDs = append(assetIDs, item.AssetID)
			}
			end++
		}
		if len(urls) > 0 {
			if err := s.startAssetProbeJob(store, profileID, companyID, candidates[start].CompanyName, urls, assetIDs, placement); err != nil {
				log.Printf("[asset-probe] start company=%d assets=%d: %v", companyID, len(assetIDs), err)
				failures++
				if firstErr == nil {
					firstErr = err
				}
				if releaseErr := store.ReleaseProbeCandidates(assetIDs); releaseErr != nil {
					log.Printf("[asset-probe] release company=%d assets=%d: %v", companyID, len(assetIDs), releaseErr)
				}
			} else {
				jobs++
				queuedAssets += len(assetIDs)
			}
		}
		start = end
	}
	message := fmt.Sprintf("queued %d job(s) for %d asset(s)", jobs, queuedAssets)
	if failures > 0 {
		message += fmt.Sprintf("; %d batch(es) failed: %v", failures, firstErr)
	}
	if jobs == 0 && failures > 0 {
		return 0, message, fmt.Errorf("no asset refresh batch could be started: %w", firstErr)
	}
	return jobs, message, nil
}

func (s *Server) startAssetProbeJob(store *db.ScanStore, profileID, companyID int64, companyName string, urls []string, assetIDs []int64, placement scanJobPlacement) error {
	scope, err := json.Marshal(map[string]any{"urls": urls})
	if err != nil {
		return fmt.Errorf("encode scope: %w", err)
	}
	ref, err := json.Marshal(map[string]any{
		"mode":      "automatic",
		"asset_ids": assetIDs,
	})
	if err != nil {
		return fmt.Errorf("encode target ref: %w", err)
	}
	job, err := store.CreateScanJob(db.CreateScanJobReq{
		CompanyID:           companyID,
		ProfileID:           profileID,
		Name:                assetProbeJobName(companyName, len(urls)),
		TargetSource:        scan.TargetSourceAssetLibrary,
		TargetSourceRef:     ref,
		Scope:               scope,
		NodePlacement:       placement.NodePlacement,
		PinnedNodeID:        placement.PinnedNodeID,
		AllowRemoteOverflow: placement.AllowRemoteOverflow,
		CreatedBy:           assetProbeCollectorCreatedBy,
	})
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	if _, err := store.StartScanJob(job.ID); err != nil {
		if cancelErr := store.CancelScanJob(job.ID); cancelErr != nil {
			log.Printf("[asset-probe] cancel job=%d after start failure: %v", job.ID, cancelErr)
		}
		return fmt.Errorf("start job %d: %w", job.ID, err)
	}
	log.Printf("[asset-probe] queued job=%d company=%d urls=%d", job.ID, companyID, len(urls))
	return nil
}

func assetProbeJobName(company string, count int) string {
	company = strings.TrimSpace(company)
	if company == "" {
		company = "company"
	}
	name := company + " · asset refresh (" + strconv.Itoa(count) + ")"
	runes := []rune(name)
	if len(runes) > 180 {
		name = string(runes[:180])
	}
	return name
}
