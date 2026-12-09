package server

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	fofaRefreshTick        = 30 * time.Second
	fofaRefreshBatch       = 5
	fofaRefreshMaxParallel = 2
)

// FofaRefreshScheduler advances due FOFA refresh plans and executes them
// through the same cache/quota-aware path as manual sync.
type FofaRefreshScheduler struct {
	s    *Server
	tick time.Duration
}

func newFofaRefreshScheduler(s *Server) *FofaRefreshScheduler {
	return &FofaRefreshScheduler{s: s, tick: fofaRefreshTick}
}

func (f *FofaRefreshScheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(f.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.step(ctx)
		}
	}
}

func (f *FofaRefreshScheduler) step(ctx context.Context) {
	if f.s.m == nil || f.s.m.pg == nil {
		return
	}
	store := f.s.m.pg.AssetSources()
	plans, err := store.ClaimDueRefreshPlans(time.Now(), fofaRefreshBatch)
	if err != nil {
		log.Printf("[fofa-refresh] claim: %v", err)
		return
	}
	if _, err := store.DeleteExpiredFOFACache(time.Now()); err != nil {
		log.Printf("[fofa-refresh] cache cleanup: %v", err)
	}
	if len(plans) == 0 {
		return
	}
	sem := make(chan struct{}, fofaRefreshMaxParallel)
	var wg sync.WaitGroup
	for _, plan := range plans {
		plan := plan
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			f.runOne(ctx, store, plan)
		}()
	}
	wg.Wait()
}

func (f *FofaRefreshScheduler) runOne(ctx context.Context, store *db.AssetSourceStore, plan db.AssetSourceRefreshPlan) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	queryID := int64(0)
	if plan.QueryID != nil {
		queryID = *plan.QueryID
	}
	result, err := f.s.executeFofaRun(runCtx, store, fofaExecutionInput{
		QueryID: queryID, CompanyID: plan.CompanyID, Query: plan.Query,
		Fields: splitCSVFofa(plan.Fields), Full: plan.Full, Page: plan.Page,
		Pages: plan.Pages, Size: plan.Size, AutoImport: plan.AutoImport,
		Authorized: plan.Authorized, CreatedBy: plan.CreatedBy,
		Origin: "scheduled", RefreshPlanID: plan.ID,
	})
	if err != nil {
		log.Printf("[fofa-refresh] plan=%d: %v", plan.ID, err)
		_ = store.FinishRefreshPlan(plan.ID, 0, "failed", err.Error())
		return
	}
	status := "succeeded"
	if result.Import != nil {
		status = "imported"
	}
	_ = store.FinishRefreshPlan(plan.ID, result.Run.ID, status, "")
	log.Printf("[fofa-refresh] plan=%d run=%d rows=%d cached=%d api=%d",
		plan.ID, result.Run.ID, result.Run.ReturnedCount, result.CachedPages, result.APIQueries)
}
