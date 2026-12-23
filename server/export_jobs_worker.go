package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

var errExportJobCancelled = errors.New("export job cancelled")

type exportJobWorker struct{ s *Server }

func newExportJobWorker(s *Server) *exportJobWorker {
	return &exportJobWorker{s: s}
}

func (w *exportJobWorker) Run(ctx context.Context) {
	store := w.s.m.pg.ExportJobs()
	_, _, _ = store.RequeueStaleRunning(ctx)
	_, _ = store.CleanupFinished(ctx)
	go w.lane(ctx, []string{"assets", "company_assets"})
	go w.lane(ctx, []string{"findings", "finding_issues"})
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _, _ = store.RequeueStaleRunning(ctx)
			_, _ = store.CleanupFinished(ctx)
		}
	}
}

func (w *exportJobWorker) lane(ctx context.Context, kinds []string) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		job, err := w.s.m.pg.ExportJobs().Claim(ctx, kinds)
		if err != nil {
			if !exportJobSleep(ctx, 2*time.Second) {
				return
			}
			continue
		}
		if job == nil {
			if !exportJobSleep(ctx, time.Second) {
				return
			}
			continue
		}
		w.runJob(ctx, job)
	}
}

func exportJobSleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (w *exportJobWorker) runJob(parent context.Context, job *db.ExportJob) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		ticks := 0
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				ticks++
				if ticks%15 == 0 {
					alive, err := w.s.m.pg.ExportJobs().Heartbeat(ctx, job.ID)
					if err == nil && !alive {
						cancel()
						return
					}
				}
				current, err := w.s.m.pg.ExportJobs().Get(ctx, job.ID, false)
				if err != nil || current.Status != "running" {
					cancel()
					return
				}
			}
		}
	}()

	progress := func(doneCount, total int) error {
		if err := ctx.Err(); err != nil {
			return errExportJobCancelled
		}
		percent := 0
		if total > 0 {
			percent = doneCount * 100 / total
			if percent > 99 {
				percent = 99
			}
		}
		alive, err := w.s.m.pg.ExportJobs().Progress(ctx, job.ID, percent, exportJobStage(job.Kind))
		if err != nil {
			return err
		}
		if !alive {
			return errExportJobCancelled
		}
		return nil
	}
	_, _ = w.s.m.pg.ExportJobs().Progress(ctx, job.ID, 0, "preparing")
	data, filename, contentType, meta, err := w.build(ctx, job, progress)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errExportJobCancelled) {
			return
		}
		_ = w.s.m.pg.ExportJobs().Fail(context.Background(), job.ID, err.Error())
		return
	}
	rawMeta, err := json.Marshal(meta)
	if err != nil {
		_ = w.s.m.pg.ExportJobs().Fail(context.Background(), job.ID, err.Error())
		return
	}
	_, _ = w.s.m.pg.ExportJobs().SucceedWithMeta(context.Background(), job.ID, filename, contentType, rawMeta, data)
}

func exportJobStage(kind string) string {
	switch kind {
	case "findings":
		return "building findings export"
	case "finding_issues":
		return "building issues export"
	case "company_assets":
		return "building company workbook"
	default:
		return "building asset export"
	}
}

func (w *exportJobWorker) build(
	ctx context.Context, job *db.ExportJob, progress exportProgressFunc,
) ([]byte, string, string, exportBuildMeta, error) {
	switch job.Kind {
	case "findings":
		filter, ids, err := findingExportParams(job)
		if err != nil {
			return nil, "", "", exportBuildMeta{}, err
		}
		data, filename, contentType, err := w.s.buildFindingsExport(ctx, job, filter, ids)
		return data, filename, contentType, exportBuildMeta{}, err
	case "finding_issues":
		data, filename, contentType, err := w.s.buildFindingIssuesExport(ctx, job)
		return data, filename, contentType, exportBuildMeta{}, err
	case "company_assets":
		var params struct {
			CompanyID int64 `json:"company_id"`
		}
		if err := json.Unmarshal(job.Params, &params); err != nil {
			return nil, "", "", exportBuildMeta{}, err
		}
		return w.s.buildCompanyAssetsExport(ctx, params.CompanyID, job.Format, progress)
	case "assets":
		var plane struct {
			Plane string `json:"plane"`
		}
		if err := json.Unmarshal(job.Params, &plane); err != nil {
			return nil, "", "", exportBuildMeta{}, err
		}
		if plane.Plane == db.AssetPlaneIntranet || plane.Plane == db.AssetPlaneCloud {
			var params planeAssetExportJobParams
			if err := json.Unmarshal(job.Params, &params); err != nil {
				return nil, "", "", exportBuildMeta{}, err
			}
			filter := params.Filter.toAssetPlaneFilter(params.Plane)
			if strings.TrimSpace(params.Format) != "" {
				job.Format = params.Format
			}
			return w.s.buildAssetPlaneExport(ctx, w.s.assetPlaneStore(), filter, job.Format, progress)
		}
		var params externalAssetExportJobParams
		if err := json.Unmarshal(job.Params, &params); err != nil {
			return nil, "", "", exportBuildMeta{}, err
		}
		aq := params.Filter.toAssetListQuery()
		if strings.TrimSpace(params.Format) != "" {
			job.Format = params.Format
		}
		return w.s.buildAssetsExport(ctx, aq, job.Format, strings.Join(params.Types, ","), progress)
	default:
		return nil, "", "", exportBuildMeta{}, errors.New("unsupported export job kind")
	}
}
