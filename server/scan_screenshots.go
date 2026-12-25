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
	scanScreenshotCollectorBatch     = 200
	scanScreenshotCollectorRetry     = 6 * time.Hour
	scanScreenshotCollectorStale     = time.Hour
	scanScreenshotCollectorCreatedBy = "screenshot-collector"
)

// collectMissingScreenshots runs one automatic screenshot pass. It is driven
// by the built-in "auto-screenshot" maintenance schedule (see
// server/scan_maintenance.go), which controls cadence, enablement and records
// the returned summary. Manual capture stays available as an immediate retry.
func (s *Server) collectMissingScreenshots(placement scanJobPlacement) (int, string, error) {
	store := s.scanStore()
	if store == nil {
		return 0, "", errors.New("database unavailable")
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
		return 0, "", fmt.Errorf("check active jobs: %w", err)
	}
	if active {
		return 0, "a screenshot job is already queued or running", nil
	}
	profileID, err := store.ScreenshotProfileID()
	if errors.Is(err, db.ErrScreenshotProfileUnavailable) {
		return 0, "http-screenshot profile is disabled or unavailable", nil
	}
	if err != nil {
		log.Printf("[screenshots] profile: %v", err)
		return 0, "", fmt.Errorf("screenshot profile: %w", err)
	}
	candidates, err := store.ClaimScreenshotCandidates(scanScreenshotCollectorBatch, scanScreenshotCollectorRetry)
	if err != nil {
		log.Printf("[screenshots] claim candidates: %v", err)
		return 0, "", fmt.Errorf("claim candidates: %w", err)
	}
	if len(candidates) == 0 {
		return 0, "no assets need a screenshot", nil
	}
	jobs := 0
	queuedAssets := 0
	failures := 0
	var firstErr error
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
			if err := s.startAutoScreenshotJob(store, profileID, companyID, candidates[start].CompanyName, urls, assetIDs, placement); err != nil {
				log.Printf("[screenshots] start company=%d assets=%d: %v", companyID, len(assetIDs), err)
				failures++
				if firstErr == nil {
					firstErr = err
				}
				if releaseErr := store.ReleaseScreenshotCandidates(assetIDs); releaseErr != nil {
					log.Printf("[screenshots] release company=%d assets=%d: %v", companyID, len(assetIDs), releaseErr)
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
		return 0, message, fmt.Errorf("no screenshot batch could be started: %w", firstErr)
	}
	return jobs, message, nil
}

func (s *Server) startAutoScreenshotJob(store *db.ScanStore, profileID, companyID int64, companyName string, urls []string, assetIDs []int64, placement scanJobPlacement) error {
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
		Name:                autoScreenshotJobName(companyName, len(urls)),
		TargetSource:        scan.TargetSourceAssetLibrary,
		TargetSourceRef:     ref,
		Scope:               scope,
		NodePlacement:       placement.NodePlacement,
		PinnedNodeID:        placement.PinnedNodeID,
		AllowRemoteOverflow: placement.AllowRemoteOverflow,
		CreatedBy:           scanScreenshotCollectorCreatedBy,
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
