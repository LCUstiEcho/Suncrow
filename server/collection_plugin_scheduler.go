package server

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	collectionPluginSyncTick        = 30 * time.Second
	collectionPluginSyncBatch       = 5
	collectionPluginSyncMaxParallel = 2
)

// CollectionPluginRegistryScheduler refreshes signed collector indexes and
// revocation documents on the schedule configured for each source.
type CollectionPluginRegistryScheduler struct {
	s    *Server
	tick time.Duration
}

func newCollectionPluginRegistryScheduler(s *Server) *CollectionPluginRegistryScheduler {
	return &CollectionPluginRegistryScheduler{s: s, tick: collectionPluginSyncTick}
}

func (c *CollectionPluginRegistryScheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(c.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.step(ctx)
		}
	}
}

func (c *CollectionPluginRegistryScheduler) step(ctx context.Context) {
	store := c.s.scanStore()
	if store == nil {
		return
	}
	sources, err := store.ClaimDueCollectionPluginSources(time.Now(), collectionPluginSyncBatch)
	if err != nil {
		log.Printf("[collection-registry] claim: %v", err)
		return
	}
	if len(sources) == 0 {
		return
	}

	sem := make(chan struct{}, collectionPluginSyncMaxParallel)
	var wg sync.WaitGroup
	for _, source := range sources {
		source := source
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			c.runOne(ctx, store, source)
		}()
	}
	wg.Wait()
}

func (c *CollectionPluginRegistryScheduler) runOne(ctx context.Context, store *db.ScanStore, source db.CollectionPluginSource) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	result, err := store.SyncScheduledCollectionPluginSource(runCtx, source.ID, "scheduler")
	if err != nil {
		log.Printf("[collection-registry] source=%d name=%q: %v", source.ID, source.Name, err)
		return
	}
	indexed, revoked := 0, 0
	if result.Index != nil {
		indexed = result.Index.Entries
	}
	if result.Revocations != nil {
		revoked = result.Revocations.Revocations
	}
	log.Printf("[collection-registry] source=%d name=%q entries=%d revocations=%d",
		source.ID, source.Name, indexed, revoked)
}
