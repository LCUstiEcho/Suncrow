package server

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// initScanPlane seeds versioned profiles, engine pack rows and the built-in
// local node. Failures are logged, not fatal: the rest of Suncrow must stay
// usable even when scan execution is not configured yet.
func (s *Server) initScanPlane() {
	store := s.scanStore()
	if store == nil {
		return
	}
	if s.m != nil && s.m.pg != nil {
		if err := s.m.pg.AssetSources().EnsureLegacyAccount(); err != nil {
			log.Printf("[fofa] migrate legacy account: %v", err)
		}
	}
	if err := store.EnsureBuiltinProfiles(); err != nil {
		log.Printf("[scan] seed profiles: %v", err)
	}
	cfg := db.ScanEngineConfig{
		Image:         strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ENGINE_IMAGE")),
		Digest:        strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ENGINE_DIGEST")),
		AllowUnpinned: strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ALLOW_UNPINNED")) == "1",
	}
	if err := store.EnsureEnginePacks(cfg); err != nil {
		log.Printf("[scan] seed engine packs: %v", err)
	}
	if _, err := store.EnsureLocalScanNode(s.dataDir, 2, nil); err != nil {
		log.Printf("[scan] local node: %v", err)
	}
	s.addSingletonRole("scan-artifact-gc", s.runScanArtifactGC)
	s.addSingletonRole("screenshot-collector", s.runScreenshotCollector)
	s.addSingletonRole("asset-probe-collector", s.runAssetProbeCollector)
	s.addSingletonRole("screenshot-thumbnail-backfill", s.runScreenshotThumbnailBackfill)
}

const (
	screenshotThumbBackfillBatch    = 200
	screenshotThumbBackfillInterval = 24 * time.Hour
)

// runScreenshotThumbnailBackfill generates thumbnails for screenshots stored
// before lazy thumbnails existed. It is idempotent: existing .thumb.jpg files
// are left alone, so the daily pass only costs a few directory stats.
func (s *Server) runScreenshotThumbnailBackfill(ctx context.Context) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.backfillScreenshotThumbnails()
		timer.Reset(screenshotThumbBackfillInterval)
	}
}

func (s *Server) backfillScreenshotThumbnails() {
	store := s.scanStore()
	if store == nil {
		return
	}
	after := ""
	created, skipped, failed := 0, 0, 0
	for {
		paths, err := store.ListScreenshotStoragePaths(after, screenshotThumbBackfillBatch)
		if err != nil {
			log.Printf("[scan] thumbnail backfill: %v", err)
			return
		}
		for _, p := range paths {
			after = p
			path, err := s.confineScanArtifactPath(p)
			if err != nil || !fileExists(path) {
				skipped++
				continue
			}
			if fileExists(path+".thumb.jpg") && !screenshotThumbnailStale(path) {
				skipped++
				continue
			}
			img, _, err := decodeScanImage(path)
			if err != nil {
				// Formats the standard library cannot decode, such as WebP,
				// simply keep serving the original.
				skipped++
				continue
			}
			if _, err := writeScreenshotThumbnail(img, path); err != nil {
				failed++
				log.Printf("[scan] thumbnail backfill %s: %v", p, err)
				continue
			}
			created++
		}
		if len(paths) < screenshotThumbBackfillBatch {
			break
		}
	}
	if created > 0 || failed > 0 {
		log.Printf("[scan] screenshot thumbnails: created=%d skipped=%d failed=%d",
			created, skipped, failed)
	}
}

// runScanArtifactGC removes scan artifacts older than the configured
// retention window. A zero or negative retention disables the task.
func (s *Server) runScanArtifactGC(ctx context.Context) {
	raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ARTIFACT_RETENTION_DAYS"))
	days := 30
	if raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			log.Printf("[scan] artifact GC disabled: invalid SUNCROW_SCAN_ARTIFACT_RETENTION_DAYS=%q", raw)
			return
		}
		days = parsed
	}
	if days == 0 {
		return
	}
	retention := time.Duration(days) * 24 * time.Hour
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		s.purgeScanArtifacts(time.Now().Add(-retention))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) purgeScanArtifacts(cutoff time.Time) {
	store := s.scanStore()
	if store == nil {
		return
	}
	for {
		items, err := store.PurgeScanArtifactsBefore(cutoff, 500)
		if err != nil {
			log.Printf("[scan] artifact GC: %v", err)
			return
		}
		for _, item := range items {
			path, err := s.confineScanArtifactPath(item.StoragePath)
			if err != nil {
				log.Printf("[scan] artifact GC: skip %d: %v", item.ID, err)
				continue
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				log.Printf("[scan] artifact GC: remove %d: %v", item.ID, err)
			}
			_ = os.Remove(path + ".thumb.jpg")
		}
		if len(items) < 500 {
			return
		}
	}
}
