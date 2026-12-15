package server

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	assetPlaneSchedulerTick     = 30 * time.Second
	assetPlaneSchedulerBatch    = 5
	assetPlaneSchedulerParallel = 2
)

type assetPlaneSourceScheduler struct {
	s    *Server
	tick time.Duration
	once sync.Once
}

func newAssetPlaneSourceScheduler(s *Server) *assetPlaneSourceScheduler {
	return &assetPlaneSourceScheduler{s: s, tick: assetPlaneSchedulerTick}
}

func (a *assetPlaneSourceScheduler) Run(ctx context.Context) {
	if a.s == nil || a.s.m == nil || a.s.m.pg == nil {
		return
	}
	a.once.Do(func() {
		if recovered, err := a.s.m.pg.AssetPlanes().RecoverInterruptedSourceSyncs(); err != nil {
			log.Printf("[asset-plane-scheduler] recover interrupted syncs: %v", err)
		} else if recovered > 0 {
			log.Printf("[asset-plane-scheduler] recovered %d interrupted source sync(s)", recovered)
		}
	})
	ticker := time.NewTicker(a.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.step(ctx)
		}
	}
}

func (a *assetPlaneSourceScheduler) step(ctx context.Context) {
	store := a.s.assetPlaneStore()
	if store == nil {
		return
	}
	due, err := store.NextDueSources(time.Now().UTC(), assetPlaneSchedulerBatch)
	if err != nil {
		log.Printf("[asset-plane-scheduler] claim due: %v", err)
		return
	}
	if len(due) == 0 {
		return
	}
	sem := make(chan struct{}, assetPlaneSchedulerParallel)
	var wg sync.WaitGroup
	for _, item := range due {
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			a.runOne(ctx, store, item)
		}()
	}
	wg.Wait()
}

func (a *assetPlaneSourceScheduler) runOne(ctx context.Context, store *db.AssetPlaneStore, item db.AssetPlaneDueSource) {
	session, err := store.BeginScheduledSourceSync(item)
	if err != nil {
		if err != db.ErrAssetPlaneSourceBusy {
			log.Printf("[asset-plane-scheduler] source=%d start: %v", item.ID, err)
		}
		return
	}
	started := time.Now()
	result, err := a.s.executeAssetPlaneSync(ctx, store, session, "scheduled")
	if err != nil {
		log.Printf("[asset-plane-scheduler] source=%d plane=%s failed: %v", item.ID, item.Plane, err)
		return
	}
	log.Printf("[asset-plane-scheduler] source=%d plane=%s succeeded in %s (%d observations, %d relations)",
		item.ID, item.Plane, time.Since(started).Round(time.Millisecond),
		result.Observations, result.Relations)
}
