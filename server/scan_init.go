package server

import (
	"log"
	"os"
	"strings"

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
}
