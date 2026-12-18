package server

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
)

const assetPlaneSyncTimeout = 10 * time.Minute

func assetPlaneSyncMode(session *db.AssetPlaneSyncSession, requested string) (actual string, full bool) {
	if session == nil {
		return "full", true
	}
	if session.SourceKind == "ad_directory" || session.SourceKind == "internal_scan" {
		return "full", true
	}
	switch requested {
	case "full":
		return "full", true
	case "incremental":
		return "incremental", false
	}
	if session.LastFullSync == nil || time.Since(session.LastFullSync.UTC()) >= 24*time.Hour {
		return "full", true
	}
	return "incremental", false
}

func applyResultCounts(result *db.AssetPlaneApplyResult) map[string]int {
	counts := map[string]int{}
	if result == nil {
		return counts
	}
	for key, value := range result.Counts {
		counts[key] = value
	}
	counts["created"] = result.Created
	counts["updated"] = result.Updated
	counts["stale"] = result.Stale
	counts["deleted"] = result.Deleted
	counts["observations"] = result.Observations
	counts["relations"] = result.Relations
	return counts
}

func withPrimaryCapability(caps []assetplane.CapabilityResult, primary assetplane.CapabilityResult) []assetplane.CapabilityResult {
	out := append([]assetplane.CapabilityResult(nil), caps...)
	for _, capability := range out {
		if capability.Key == primary.Key {
			return out
		}
	}
	return append(out, primary)
}

func (s *Server) executeAssetPlaneSync(ctx context.Context, store *db.AssetPlaneStore, session *db.AssetPlaneSyncSession, requestedMode string) (*db.AssetPlaneApplyResult, error) {
	if store == nil || session == nil {
		return nil, fmt.Errorf("asset plane sync session is unavailable")
	}
	started := time.Now()
	counts := map[string]int{}
	fail := func(err error) (*db.AssetPlaneApplyResult, error) {
		if err != nil {
			err = fmt.Errorf("%s", sanitizeAssetPlaneError(err.Error(), session.Runtime.Credentials))
		}
		if failErr := store.FailSourceSync(session, err, counts, time.Since(started)); failErr != nil {
			log.Printf("[asset-plane-sync] source=%d record failure: %v", session.SourceID, failErr)
		}
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, assetPlaneSyncTimeout)
	defer cancel()

	switch session.SourceKind {
	case "ad_directory":
		snap, err := assetplane.CollectAD(runCtx, session.Runtime, true)
		if err != nil {
			return fail(fmt.Errorf("AD collection failed: %w", err))
		}
		result, err := s.m.pg.AssetIngest().ApplyADSnapshot(session.OwnerScopeID, session.Runtime, snap)
		if err != nil {
			return fail(fmt.Errorf("apply AD snapshot: %w", err))
		}
		counts = applyResultCounts(result)
		cursor := map[string]any{"last_full_at": snap.StartedAt.UTC().Format(time.RFC3339)}
		rootDomain := ""
		if snap.Forest != nil {
			rootDomain = snap.Forest.RootDomain
		}
		if rootDomain == "" && len(snap.Domains) > 0 {
			rootDomain = snap.Domains[0].FQDN
		}
		caps := withPrimaryCapability(snap.Capabilities, assetplane.CapabilityResult{
			Key: "ad_directory", State: "ready",
			Detail: map[string]any{
				"domain":    rootDomain,
				"full":      snap.Full,
				"complete":  snap.Complete,
				"computers": len(snap.Computers),
				"users":     len(snap.Users),
				"groups":    len(snap.Groups),
			},
		})
		if _, err := store.CompleteSourceSync(session, "full", counts, cursor, caps, time.Since(started)); err != nil {
			return fail(fmt.Errorf("record AD sync completion: %w", err))
		}
		return result, nil

	case "entra_directory":
		actual, full := assetPlaneSyncMode(session, requestedMode)
		snap, err := assetplane.CollectEntra(runCtx, session.Runtime, full)
		if err != nil {
			return fail(fmt.Errorf("Entra collection failed: %w", err))
		}
		result, err := s.m.pg.AssetIngest().ApplyEntraSnapshot(session.OwnerScopeID, session.Runtime, snap)
		if err != nil {
			return fail(fmt.Errorf("apply Entra snapshot: %w", err))
		}
		counts = applyResultCounts(result)
		if snap.Full {
			actual = "full"
		}
		caps := withPrimaryCapability(snap.Capabilities, assetplane.CapabilityResult{
			Key: "entra_directory", State: "ready",
			Detail: map[string]any{
				"tenant_id": snap.TenantID, "full": snap.Full,
				"identities": len(snap.Identities), "apps": len(snap.Apps), "devices": len(snap.Devices),
			},
		})
		if _, err := store.CompleteSourceSync(session, actual, counts, snap.Cursor, caps, time.Since(started)); err != nil {
			return fail(fmt.Errorf("record Entra sync completion: %w", err))
		}
		return result, nil

	case "internal_scan":
		caps := []assetplane.CapabilityResult{{Key: "internal_scan", State: "ready"}}
		if _, err := store.CompleteSourceSync(session, "full", counts, map[string]any{}, caps, time.Since(started)); err != nil {
			return fail(err)
		}
		return newEmptyAssetPlaneResult(), nil

	default:
		return fail(fmt.Errorf("unsupported source kind %q", session.SourceKind))
	}
}

func newEmptyAssetPlaneResult() *db.AssetPlaneApplyResult {
	return &db.AssetPlaneApplyResult{Counts: map[string]int{}}
}
