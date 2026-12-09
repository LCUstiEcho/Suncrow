package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/notify"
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
		f.notifyFailure(ctx, plan, err)
		return
	}
	status := "succeeded"
	if result.Import != nil {
		status = "imported"
	}
	if result.Diff != nil && !result.Diff.Baseline &&
		result.Diff.AddedCount+result.Diff.RemovedCount+result.Diff.ChangedCount > 0 {
		f.notifyDiff(ctx, plan, result.Diff)
	}
	_ = store.FinishRefreshPlan(plan.ID, result.Run.ID, status, "")
	log.Printf("[fofa-refresh] plan=%d run=%d rows=%d cached=%d api=%d",
		plan.ID, result.Run.ID, result.Run.ReturnedCount, result.CachedPages, result.APIQueries)
}

func (f *FofaRefreshScheduler) notifyFailure(ctx context.Context, plan db.AssetSourceRefreshPlan, cause error) {
	if f.s.m == nil || f.s.m.pg == nil || cause == nil || ctx.Err() != nil {
		return
	}
	var company string
	_ = f.s.m.pg.QueryRow(`SELECT COALESCE(name,'') FROM companies WHERE id=$1`, plan.CompanyID).Scan(&company)
	if company == "" {
		company = "-"
	}
	planName := plan.Name
	if planName == "" {
		planName = fmt.Sprintf("#%d", plan.ID)
	}
	summary := fmt.Sprintf("Company: %s · Plan: %s · Query: %s · Error: %s", company, planName, plan.Query, cause.Error())
	detailURL := ""
	if base := notifyPublicBaseURL(f.s.m.pg); base != "" {
		detailURL = strings.TrimRight(base, "/") + "/function/sync"
	}
	snap := notify.Snapshot{
		Kind:            notify.EventAssetSourceFailed,
		Headline:        fmt.Sprintf("FOFA refresh failed: %s", planName),
		Summary:         summary,
		DetailURL:       detailURL,
		RefreshPlanID:   plan.ID,
		RefreshPlanName: planName,
		RefreshError:    cause.Error(),
	}
	if _, _, err := f.s.m.pg.AddNotificationEventDeduped(
		ctx, notify.EventAssetSourceFailed, 0, snap, fofaFailureDedupeKey(plan.ID, cause, time.Now()),
	); err != nil {
		log.Printf("[fofa-refresh] notify failure plan=%d: %v", plan.ID, err)
	}
}

// fofaFailureDedupeKey keeps a persistently failing plan to at most one alert
// per error signature per UTC day. Changing the error (for example quota
// exhausted -> network failure) is a new signal and alerts again.
func fofaFailureDedupeKey(planID int64, cause error, now time.Time) string {
	signature := ""
	if cause != nil {
		sum := sha256.Sum256([]byte(strings.TrimSpace(cause.Error())))
		signature = fmt.Sprintf("%x", sum[:8])
	}
	return fmt.Sprintf("fofa-refresh-failed:%d:%s:%s", planID, signature, now.UTC().Format("20060102"))
}

func (f *FofaRefreshScheduler) notifyDiff(ctx context.Context, plan db.AssetSourceRefreshPlan, diff *db.AssetSourceRunDiff) {
	if f.s.m == nil || f.s.m.pg == nil || diff == nil {
		return
	}
	var company string
	_ = f.s.m.pg.QueryRow(`SELECT COALESCE(name,'') FROM companies WHERE id=$1`, plan.CompanyID).Scan(&company)
	if company == "" {
		company = "-"
	}
	planName := plan.Name
	if planName == "" {
		planName = fmt.Sprintf("#%d", plan.ID)
	}
	sample := ""
	if len(diff.Added) > 0 && diff.Added[0].Host != "" {
		sample = " · new: " + diff.Added[0].Host
	}
	detailURL := ""
	if base := notifyPublicBaseURL(f.s.m.pg); base != "" {
		detailURL = strings.TrimRight(base, "/") + "/function/sync"
	}
	snap := notify.Snapshot{
		Kind:              notify.EventAssetSourceDiff,
		Headline:          fmt.Sprintf("FOFA refresh: %d new, %d removed, %d changed", diff.AddedCount, diff.RemovedCount, diff.ChangedCount),
		Summary:           fmt.Sprintf("Company: %s · Plan: %s · Query: %s%s", company, planName, plan.Query, sample),
		DetailURL:         detailURL,
		AssetSourceDiffID: diff.ID,
		RefreshPlanID:     plan.ID,
		RefreshPlanName:   planName,
		AddedCount:        diff.AddedCount,
		RemovedCount:      diff.RemovedCount,
		ChangedCount:      diff.ChangedCount,
	}
	if _, _, err := f.s.m.pg.AddNotificationEventDeduped(ctx, notify.EventAssetSourceDiff, 0, snap, fmt.Sprintf("fofa-diff:%d", diff.ID)); err != nil {
		log.Printf("[fofa-refresh] notify diff=%d: %v", diff.ID, err)
	}
}
