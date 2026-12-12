package server

import (
	"context"
	"log"
	"time"
)

// runAccessArtifactGC expires artifact storage according to the expires_at
// stamped by ArtifactStore.Put (30 days by default). It never deletes action or
// audit rows, so hashes and approvals remain explainable after blob cleanup.
func (s *Server) runAccessArtifactGC(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		_, _ = s.purgeAccessArtifacts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) purgeAccessArtifacts(ctx context.Context) (int, error) {
	svc, _, err := s.accessPlane()
	if err != nil || svc.Artifacts == nil {
		return 0, err
	}
	removed := 0
	for {
		items, err := s.accessDB().ListExpiredPostexArtifacts(ctx, 500)
		if err != nil {
			return removed, err
		}
		batchRemoved := 0
		for _, artifact := range items {
			if err := svc.Artifacts.Remove(ctx, artifact); err != nil {
				log.Printf("[access] artifact GC: remove %d: %v", artifact.ID, err)
				continue
			}
			removed++
			batchRemoved++
		}
		if len(items) < 500 || batchRemoved == 0 {
			return removed, nil
		}
	}
}
