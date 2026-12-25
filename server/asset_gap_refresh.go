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

const (
	assetGapRefreshStartupDelay = 20 * time.Second
	assetGapRefreshTick         = 5 * time.Second
	assetGapRefreshReconcile    = 5 * time.Minute
	assetGapRefreshStaleAfter   = 30 * time.Minute
	assetGapRefreshLease        = 5 * time.Minute
)

func assetGapAutoRefreshEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_ASSET_GAP_AUTO_REFRESH"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func (s *Server) runAssetGapRefresh(ctx context.Context) {
	if !assetGapAutoRefreshEnabled() {
		log.Printf("[asset-gaps] automatic refresh disabled by SUNCROW_ASSET_GAP_AUTO_REFRESH")
		return
	}
	timer := time.NewTimer(assetGapRefreshStartupDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	ticker := time.NewTicker(assetGapRefreshTick)
	defer ticker.Stop()
	var lastReconcile time.Time
	for {
		reconcile := lastReconcile.IsZero() || time.Since(lastReconcile) >= assetGapRefreshReconcile
		s.assetGapRefreshCycle(ctx, reconcile)
		if reconcile {
			lastReconcile = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) assetGapRefreshCycle(ctx context.Context, reconcile bool) {
	store := s.m.PG()
	if store == nil {
		return
	}
	if reconcile {
		if _, err := store.EnqueueStaleExternalGapRefreshes(ctx, assetGapRefreshStaleAfter); err != nil {
			log.Printf("[asset-gaps] enqueue stale scopes: %v", err)
		}
	}
	leaseOwner := strings.TrimSpace(s.instanceID)
	if leaseOwner == "" {
		leaseOwner = "asset-gap-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	for {
		if ctx.Err() != nil {
			return
		}
		claim, err := store.ClaimExternalAssetGapRefresh(ctx, leaseOwner, assetGapRefreshLease)
		if err != nil {
			log.Printf("[asset-gaps] claim refresh: %v", err)
			return
		}
		if claim == nil {
			return
		}
		started := time.Now()
		results, refreshErr := store.CollectionGaps().Refresh(ctx, claim.CompanyID, db.AssetPlaneExternal)
		if refreshErr != nil {
			if err := store.FailExternalAssetGapRefresh(ctx, claim, leaseOwner, refreshErr); err != nil {
				log.Printf("[asset-gaps] record failed refresh scope=%d: %v", claim.OwnerScopeID, err)
			}
			log.Printf("[asset-gaps] refresh scope=%d failed after %s: %v",
				claim.OwnerScopeID, time.Since(started).Round(time.Millisecond), refreshErr)
			continue
		}
		if err := store.CompleteExternalAssetGapRefresh(ctx, claim, leaseOwner); err != nil {
			log.Printf("[asset-gaps] complete refresh scope=%d: %v", claim.OwnerScopeID, err)
			return
		}
		closed := 0
		for _, result := range results {
			closed += result.Closed
		}
		log.Printf("[asset-gaps] refreshed scope=%d seq=%d closed=%d in %s",
			claim.OwnerScopeID, claim.RequestedSeq, closed,
			time.Since(started).Round(time.Millisecond))
	}
}

func (s *Server) markExternalAssetGapRefresh(ctx context.Context, assetIDs []int64) {
	if s.m == nil || s.m.PG() == nil || len(assetIDs) == 0 {
		return
	}
	if _, err := s.m.PG().MarkExternalAssetGapRefresh(ctx, assetIDs); err != nil {
		log.Printf("[asset-gaps] queue refresh for %d completed assets: %v", len(assetIDs), err)
	}
}
