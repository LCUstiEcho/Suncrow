package server

import (
	"context"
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
	assetProbeCollectorTick      = 10 * time.Minute
	assetProbeCollectorDelay     = 30 * time.Second
	assetProbeCollectorBatch     = 200
	assetProbeCollectorRetry     = 6 * time.Hour
	assetProbeCollectorCreatedBy = "asset-probe-collector"
)

// runAssetProbeCollector refreshes HTTP status and favicon for library assets.
// It is the task-less counterpart of the panel-side HTTP completion lane and
// also fills favicon hashes for assets that already have a status code.
func (s *Server) runAssetProbeCollector(ctx context.Context) {
	timer := time.NewTimer(assetProbeCollectorDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	s.collectAssetProbes()
	ticker := time.NewTicker(assetProbeCollectorTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.collectAssetProbes()
		}
	}
}

func (s *Server) collectAssetProbes() {
	store := s.scanStore()
	if store == nil {
		return
	}
	profileID, err := store.AssetRefreshProfileID()
	if errors.Is(err, db.ErrAssetRefreshProfileUnavailable) {
		return
	}
	if err != nil {
		log.Printf("[asset-probe] profile: %v", err)
		return
	}
	candidates, err := store.ClaimProbeCandidates(assetProbeCollectorBatch, assetProbeCollectorRetry)
	if err != nil {
		log.Printf("[asset-probe] claim candidates: %v", err)
		return
	}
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
			if err := s.startAssetProbeJob(store, profileID, companyID, candidates[start].CompanyName, urls, assetIDs); err != nil {
				log.Printf("[asset-probe] start company=%d assets=%d: %v", companyID, len(assetIDs), err)
				if releaseErr := store.ReleaseProbeCandidates(assetIDs); releaseErr != nil {
					log.Printf("[asset-probe] release company=%d assets=%d: %v", companyID, len(assetIDs), releaseErr)
				}
			}
		}
		start = end
	}
}

func (s *Server) startAssetProbeJob(store *db.ScanStore, profileID, companyID int64, companyName string, urls []string, assetIDs []int64) error {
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
		CompanyID:       companyID,
		ProfileID:       profileID,
		Name:            assetProbeJobName(companyName, len(urls)),
		TargetSource:    scan.TargetSourceAssetLibrary,
		TargetSourceRef: ref,
		Scope:           scope,
		NodePlacement:   scan.NodePlacementAuto,
		CreatedBy:       assetProbeCollectorCreatedBy,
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
