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
	scanScreenshotCollectorTick      = 2 * time.Minute
	scanScreenshotCollectorDelay     = 20 * time.Second
	scanScreenshotCollectorBatch     = 200
	scanScreenshotCollectorRetry     = 6 * time.Hour
	scanScreenshotCollectorStale     = time.Hour
	scanScreenshotCollectorCreatedBy = "screenshot-collector"
)

// runScreenshotCollector continuously fills missing asset screenshots. Manual
// capture stays available as an immediate retry, but normal operation should
// not require the operator to click every asset.
func (s *Server) runScreenshotCollector(ctx context.Context) {
	timer := time.NewTimer(scanScreenshotCollectorDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	s.collectMissingScreenshots()
	ticker := time.NewTicker(scanScreenshotCollectorTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.collectMissingScreenshots()
		}
	}
}

func (s *Server) collectMissingScreenshots() {
	store := s.scanStore()
	if store == nil {
		return
	}
	if n, err := store.ClearInvalidScreenshotRefs(); err != nil {
		log.Printf("[screenshots] clear invalid references: %v", err)
	} else if n > 0 {
		log.Printf("[screenshots] cleared %d unreadable screenshot reference(s)", n)
	}
	if n, err := store.LinkHTTPScreenshotSiblings(); err != nil {
		log.Printf("[screenshots] link https siblings: %v", err)
	} else if n > 0 {
		log.Printf("[screenshots] linked %d http asset(s) to https screenshots", n)
	}
	if n, err := store.LinkRedirectScreenshotSiblings(); err != nil {
		log.Printf("[screenshots] link redirect siblings: %v", err)
	} else if n > 0 {
		log.Printf("[screenshots] linked %d redirect asset(s) to www screenshots", n)
	}
	if ids, err := store.StaleScreenshotJobs(scanScreenshotCollectorStale); err != nil {
		log.Printf("[screenshots] list stale jobs: %v", err)
	} else {
		for _, id := range ids {
			if err := store.CancelScanJob(id); err != nil {
				log.Printf("[screenshots] cancel stale job=%d: %v", id, err)
				continue
			}
			log.Printf("[screenshots] cancelled stale job=%d", id)
		}
	}
	active, err := store.HasActiveScreenshotJob()
	if err != nil {
		log.Printf("[screenshots] check active jobs: %v", err)
		return
	}
	if active {
		return
	}
	profileID, err := store.ScreenshotProfileID()
	if errors.Is(err, db.ErrScreenshotProfileUnavailable) {
		return
	}
	if err != nil {
		log.Printf("[screenshots] profile: %v", err)
		return
	}
	candidates, err := store.ClaimScreenshotCandidates(scanScreenshotCollectorBatch, scanScreenshotCollectorRetry)
	if err != nil {
		log.Printf("[screenshots] claim candidates: %v", err)
		return
	}
	for start := 0; start < len(candidates); {
		companyID := candidates[start].CompanyID
		end := start
		urls := make([]string, 0, scanScreenshotCollectorBatch)
		assetIDs := make([]int64, 0, scanScreenshotCollectorBatch)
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
			if err := s.startAutoScreenshotJob(store, profileID, companyID, candidates[start].CompanyName, urls, assetIDs); err != nil {
				log.Printf("[screenshots] start company=%d assets=%d: %v", companyID, len(assetIDs), err)
				if releaseErr := store.ReleaseScreenshotCandidates(assetIDs); releaseErr != nil {
					log.Printf("[screenshots] release company=%d assets=%d: %v", companyID, len(assetIDs), releaseErr)
				}
			}
		}
		start = end
	}
}

func (s *Server) startAutoScreenshotJob(store *db.ScanStore, profileID, companyID int64, companyName string, urls []string, assetIDs []int64) error {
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
		Name:            autoScreenshotJobName(companyName, len(urls)),
		TargetSource:    scan.TargetSourceAssetLibrary,
		TargetSourceRef: ref,
		Scope:           scope,
		NodePlacement:   scan.NodePlacementAuto,
		CreatedBy:       scanScreenshotCollectorCreatedBy,
	})
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	if _, err := store.StartScanJob(job.ID); err != nil {
		if cancelErr := store.CancelScanJob(job.ID); cancelErr != nil {
			log.Printf("[screenshots] cancel job=%d after start failure: %v", job.ID, cancelErr)
		}
		return fmt.Errorf("start job %d: %w", job.ID, err)
	}
	log.Printf("[screenshots] queued job=%d company=%d urls=%d", job.ID, companyID, len(urls))
	return nil
}

func autoScreenshotJobName(company string, count int) string {
	company = strings.TrimSpace(company)
	if company == "" {
		company = "company"
	}
	name := company + " · automatic screenshots (" + strconv.Itoa(count) + ")"
	runes := []rune(name)
	if len(runes) > 180 {
		name = string(runes[:180])
	}
	return name
}
