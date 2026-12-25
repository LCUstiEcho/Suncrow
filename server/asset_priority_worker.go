package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
)

const (
	assetPriorityWorkerDelay = 15 * time.Second
	assetPriorityWorkerTick  = 15 * time.Second
	assetPriorityWorkerBatch = 25
	assetPriorityWorkerLease = 5 * time.Minute
)

// runAssetPriorityRecomputeWorker drains the durable evidence-change queue.
// Recalculation only reads stored evidence; collection stays with the task
// actions that already own scope and policy checks.
func (s *Server) runAssetPriorityRecomputeWorker(ctx context.Context) {
	if as := s.assetStore(); as != nil {
		needDrain := false
		modelVersion, err := agent.ActiveAssetPriorityModelVersion(as)
		if err != nil {
			log.Printf("[asset-priority] load active model version: %v; using built-in default", err)
			modelVersion = agent.AssetPriorityModelVersion()
		}
		if queued, err := as.EnqueueAssetPriorityModelBackfill(modelVersion); err != nil {
			log.Printf("[asset-priority] model backfill enqueue: %v", err)
		} else if queued > 0 {
			log.Printf("[asset-priority] queued %d assets for model %s backfill", queued, modelVersion)
			needDrain = true
		}
		if queued, err := as.EnqueueAssetPriorityConfidenceBackfill(); err != nil {
			log.Printf("[asset-priority] confidence backfill enqueue: %v", err)
		} else if queued > 0 {
			log.Printf("[asset-priority] queued %d assets for confidence backfill", queued)
			needDrain = true
		}
		if needDrain {
			s.recomputeAssetPriorityQueue(ctx)
		}
	}
	timer := time.NewTimer(assetPriorityWorkerDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	s.recomputeAssetPriorityQueue(ctx)
	s.runAssetPriorityCalibrationOnce(ctx)
	nextCalibration := time.Now().Add(6 * time.Hour)
	ticker := time.NewTicker(assetPriorityWorkerTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.recomputeAssetPriorityQueue(ctx)
			if time.Now().After(nextCalibration) {
				s.runAssetPriorityCalibrationOnce(ctx)
				nextCalibration = time.Now().Add(6 * time.Hour)
			}
		}
	}
}

const assetPriorityCalibrationInterval = 7 * 24 * time.Hour

// runAssetPriorityCalibrationOnce builds a periodic assessment from the last
// 30 days of observed outcomes. The database enforces the 7-day cadence, and
// the assessment never mutates the active model by itself.
func (s *Server) runAssetPriorityCalibrationOnce(ctx context.Context) {
	as := s.assetStore()
	if as == nil {
		return
	}
	if err := ctx.Err(); err != nil {
		return
	}
	since := time.Now().UTC().AddDate(0, 0, -30)
	metrics, err := as.AssetPriorityCalibrationMetrics(nil, false, since)
	if err != nil {
		log.Printf("[asset-priority] calibration metrics: %v", err)
		return
	}
	cfg, err := agent.LoadActiveAssetPriorityModelConfig(as)
	if err != nil {
		log.Printf("[asset-priority] calibration load active model: %v", err)
		return
	}
	assessment := agent.BuildAssetPriorityCalibrationAssessment(metrics, &cfg, time.Now().UTC())
	raw, err := json.Marshal(assessment)
	if err != nil {
		log.Printf("[asset-priority] calibration marshal: %v", err)
		return
	}
	run, inserted, err := as.RecordAssetPriorityCalibrationRun(cfg.ModelVersion, assessment.Status, metrics.ActionTotal, raw, assetPriorityCalibrationInterval)
	if err != nil {
		log.Printf("[asset-priority] calibration persist: %v", err)
		return
	}
	if inserted && run != nil {
		log.Printf("[asset-priority] calibration run=%d status=%s recommendations=%d", run.RunID, run.Status, len(assessment.Recommendations))
	}
}

func (s *Server) recomputeAssetPriorityQueue(ctx context.Context) {
	as := s.assetStore()
	if as == nil {
		return
	}
	host, _ := os.Hostname()
	workerID := fmt.Sprintf("priority-%s-%d", host, os.Getpid())
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		jobs, err := as.ClaimAssetScoreRecomputeJobs(workerID, assetPriorityWorkerBatch, assetPriorityWorkerLease)
		if err != nil {
			log.Printf("[asset-priority] claim: %v", err)
			return
		}
		if len(jobs) == 0 {
			return
		}
		for _, job := range jobs {
			if err := ctx.Err(); err != nil {
				return
			}
			reason := strings.Join(job.Reasons, ",")
			if reason == "" {
				reason = "evidence_changed"
			}
			_, recomputeErr := agent.RecomputeGlobalAssetPriorityByIDWithReason(ctx, as, job.AssetID, reason)
			if recomputeErr != nil && errors.Is(recomputeErr, agent.ErrAssetPriorityNotFound) {
				// The asset was deleted or moved out of the external plane after
				// enqueueing. Nothing remains to score, so drain the job.
				if _, err := as.CompleteAssetScoreRecomputeJob(job.AssetID, workerID); err != nil {
					log.Printf("[asset-priority] complete missing asset=%d: %v", job.AssetID, err)
				}
				continue
			}
			if recomputeErr != nil {
				if _, err := as.FailAssetScoreRecomputeJob(job.AssetID, workerID, recomputeErr.Error()); err != nil {
					log.Printf("[asset-priority] fail asset=%d: %v", job.AssetID, err)
				}
				continue
			}
			if _, err := as.CompleteAssetScoreRecomputeJob(job.AssetID, workerID); err != nil {
				log.Printf("[asset-priority] complete asset=%d: %v", job.AssetID, err)
			}
		}
		if len(jobs) < assetPriorityWorkerBatch {
			return
		}
	}
}
