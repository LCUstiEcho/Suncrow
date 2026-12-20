package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/report"
)

type findingExportJobParams struct {
	Scope       string  `json:"scope"`
	FilterQuery string  `json:"filter_query,omitempty"`
	IDs         []int64 `json:"ids,omitempty"`
}

func exportJobCreatedBy(r *http.Request) string {
	if principal := principalFromContext(r); principal != nil && principal.User != nil {
		if principal.User.Username != "" {
			return principal.User.Username
		}
		return strconv.FormatInt(principal.User.ID, 10)
	}
	return "operator"
}

func writeExportJobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrExportJobNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrExportJobInvalidState):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// GET /api/export-jobs?kind=findings&limit=20
func (s *Server) listExportJobs(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	items, err := s.m.pg.ExportJobs().List(
		r.Context(), exportJobCreatedBy(r), strings.TrimSpace(r.URL.Query().Get("kind")), limit,
	)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// POST /api/export-jobs/findings
func (s *Server) createFindingExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		Format  string  `json:"format"`
		Scope   string  `json:"scope"`
		Filters string  `json:"filters"`
		IDs     []int64 `json:"ids"`
	}
	if !decodeProxyBody(w, r, &body) {
		return
	}
	switch body.Format {
	case "md-single", "md-zip", "csv", "json":
	default:
		writeErr(w, http.StatusBadRequest, "bad format")
		return
	}
	switch body.Scope {
	case "all", "filtered":
		body.IDs = nil
	case "selected":
		if len(body.IDs) == 0 {
			writeErr(w, http.StatusBadRequest, "no findings selected")
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "bad scope")
		return
	}
	params := findingExportJobParams{Scope: body.Scope, FilterQuery: body.Filters, IDs: body.IDs}
	raw, err := json.Marshal(params)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().Create(r.Context(), "findings", body.Format, raw, exportJobCreatedBy(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	go s.runFindingExportJob(job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) runFindingExportJob(jobID int64) {
	ctx := context.Background()
	store := s.m.pg.ExportJobs()
	job, err := store.Get(ctx, jobID, false)
	if err != nil || job.Status == "cancelled" {
		return
	}
	if err := store.MarkRunning(ctx, jobID, 5, "collecting findings"); err != nil {
		return
	}
	var params findingExportJobParams
	if err := json.Unmarshal(job.Params, &params); err != nil {
		_ = store.Fail(ctx, jobID, "decode export parameters: "+err.Error())
		return
	}
	var ids []int64
	var filter db.FindingFilter
	switch params.Scope {
	case "selected":
		ids = params.IDs
	case "all":
	case "filtered":
		values, err := url.ParseQuery(params.FilterQuery)
		if err != nil {
			_ = store.Fail(ctx, jobID, "decode export filters: "+err.Error())
			return
		}
		filter = findingFilterFromQuery(values)
	default:
		_ = store.Fail(ctx, jobID, "invalid export scope")
		return
	}
	if ok, _ := store.Progress(ctx, jobID, 20, "loading evidence"); !ok {
		return
	}
	result, filename, contentType, err := s.buildFindingsExport(ctx, job, filter, ids)
	if err != nil {
		_ = store.Fail(ctx, jobID, err.Error())
		return
	}
	if ok, _ := store.Progress(ctx, jobID, 90, "finalizing download"); !ok {
		return
	}
	if _, err := store.Succeed(ctx, jobID, filename, contentType, result); err != nil {
		_ = store.Fail(ctx, jobID, err.Error())
	}
}

func (s *Server) buildFindingsExport(ctx context.Context, job *db.ExportJob, filter db.FindingFilter, ids []int64) ([]byte, string, string, error) {
	fs, err := s.m.pg.ListFindingsForExport(filter, ids)
	if err != nil {
		return nil, "", "", err
	}
	stage, err := os.MkdirTemp("", "suncrow-finding-export-job-")
	if err != nil {
		return nil, "", "", err
	}
	defer os.RemoveAll(stage)
	if err := s.evidenceStore().StageFindingsExport(ctx, fs, stage, job.Format == "md-zip"); err != nil {
		return nil, "", "", err
	}
	now := time.Now()
	stamp := now.Format("20060102-150405")
	switch job.Format {
	case "md-single":
		return []byte(report.FindingsMarkdown(fs, now)), "findings-" + stamp + ".md", "text/markdown; charset=utf-8", nil
	case "md-zip":
		path := filepath.Join(stage, "findings.zip")
		if err := buildFindingsEvidenceZip(path, fs, stage, now); err != nil {
			return nil, "", "", err
		}
		raw, err := os.ReadFile(path)
		return raw, "findings-" + stamp + ".zip", "application/zip", err
	case "csv":
		return []byte(report.FindingsCSV(fs)), "findings-" + stamp + ".csv", "text/csv; charset=utf-8", nil
	case "json":
		assets := s.resolveFindingAssets(fs)
		out := make([]FindingDTO, 0, len(fs))
		for _, f := range fs {
			for i := range f.TrafficBindings {
				f.TrafficBindings[i].Snapshot.ReqHead = ""
				f.TrafficBindings[i].Snapshot.RespHead = ""
			}
			out = append(out, findingFromDB(f, assets))
		}
		s.attachFindingCaseIDs(out)
		raw, err := json.MarshalIndent(out, "", "  ")
		return raw, "findings-" + stamp + ".json", "application/json; charset=utf-8", err
	default:
		return nil, "", "", fmt.Errorf("unsupported export format %q", job.Format)
	}
}

// GET /api/export-jobs/{id}
func (s *Server) getExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	job, err := s.m.pg.ExportJobs().Get(r.Context(), id, false)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// GET /api/export-jobs/{id}/download
func (s *Server) downloadExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	job, err := s.m.pg.ExportJobs().Get(r.Context(), id, true)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	if job.Status != "succeeded" {
		writeErr(w, http.StatusConflict, "export is not ready")
		return
	}
	w.Header().Set("Content-Type", job.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, job.Filename))
	w.Header().Set("Content-Length", strconv.Itoa(len(job.Result)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(job.Result)
}

// POST /api/export-jobs/{id}/cancel
func (s *Server) cancelExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	job, err := s.m.pg.ExportJobs().Cancel(r.Context(), id)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// POST /api/export-jobs/{id}/retry
func (s *Server) retryExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	job, err := s.m.pg.ExportJobs().Retry(r.Context(), id, exportJobCreatedBy(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	go s.runFindingExportJob(job.ID)
	writeJSON(w, http.StatusAccepted, job)
}
