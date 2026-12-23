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

// findingIssueMap resolves finding id -> current active issue id for exports
// that do not go through the FindingDTO presenter (CSV / Markdown / ZIP).
func (s *Server) findingIssueMap(fs []*db.DBFinding) map[int64]int64 {
	if s.m == nil || s.m.pg == nil || len(fs) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(fs))
	for _, f := range fs {
		if f != nil && f.ID > 0 {
			ids = append(ids, f.ID)
		}
	}
	out, err := s.m.pg.FindingCaseIDsByFindingIDs(ids)
	if err != nil {
		return nil
	}
	return out
}

func exportJobOwner(r *http.Request) db.ExportJobOwner {
	owner := db.ExportJobOwner{Name: exportJobCreatedBy(r)}
	if principal := principalFromContext(r); principal != nil && principal.User != nil {
		owner.UserID = principal.User.ID
	}
	return owner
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

func exportJobID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

// GET /api/export-jobs?kind=findings&status=active&limit=20
func (s *Server) listExportJobs(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	owner := exportJobOwner(r)
	items, err := s.m.pg.ExportJobs().ListForOwner(r.Context(), owner,
		strings.TrimSpace(q.Get("kind")), strings.TrimSpace(q.Get("status")), limit)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	unread, err := s.m.pg.ExportJobs().UnreadCount(r.Context(), owner)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "unread": unread})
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
	job, err := s.m.pg.ExportJobs().CreateForOwner(r.Context(), "findings", body.Format, raw, exportJobOwner(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

// POST /api/export-jobs/ack
func (s *Server) acknowledgeExportJobs(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if r.ContentLength != 0 && !decodeProxyBody(w, r, &body) {
		return
	}
	updated, err := s.m.pg.ExportJobs().Acknowledge(r.Context(), exportJobOwner(r), body.IDs)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	unread, _ := s.m.pg.ExportJobs().UnreadCount(r.Context(), exportJobOwner(r))
	writeJSON(w, http.StatusOK, map[string]any{"acknowledged": updated, "unread": unread})
}

// DELETE /api/export-jobs/{id}
func (s *Server) deleteExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := exportJobID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	owner := exportJobOwner(r)
	if err := s.m.pg.ExportJobs().DeleteForOwner(r.Context(), id, owner); err != nil {
		writeExportJobError(w, err)
		return
	}
	unread, _ := s.m.pg.ExportJobs().UnreadCount(r.Context(), owner)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": 1, "unread": unread})
}

// POST /api/export-jobs/cleanup
func (s *Server) clearFinishedExportJobs(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	owner := exportJobOwner(r)
	deleted, err := s.m.pg.ExportJobs().DeleteFinishedForOwner(r.Context(), owner)
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	unread, _ := s.m.pg.ExportJobs().UnreadCount(r.Context(), owner)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "unread": unread})
}

// GET /api/export-jobs/{id}
func (s *Server) getExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := exportJobID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().GetForOwner(r.Context(), id, exportJobOwner(r), false)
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
	id, err := exportJobID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().GetForOwner(r.Context(), id, exportJobOwner(r), true)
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
	var meta struct {
		FieldSchema string `json:"field_schema"`
	}
	if len(job.Meta) > 0 && json.Unmarshal(job.Meta, &meta) == nil && meta.FieldSchema != "" {
		w.Header().Set("X-Suncrow-Field-Schema", meta.FieldSchema)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(job.Result)
}

// POST /api/export-jobs/{id}/cancel
func (s *Server) cancelExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := exportJobID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().CancelForOwner(r.Context(), id, exportJobOwner(r))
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
	id, err := exportJobID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().RetryForOwner(r.Context(), id, exportJobOwner(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) buildFindingsExport(ctx context.Context, job *db.ExportJob, filter db.FindingFilter, ids []int64) ([]byte, string, string, error) {
	fs, err := s.m.pg.ListFindingsForExport(filter, ids)
	if err != nil {
		return nil, "", "", err
	}
	issues := s.findingIssueMap(fs)
	stage, err := os.MkdirTemp("", "suncrow-finding-export-job-")
	if err != nil {
		return nil, "", "", err
	}
	defer os.RemoveAll(stage)
	if err := s.evidenceStore().StageFindingsExport(ctx, fs, stage, job.Format == "md-zip"); err != nil {
		return nil, "", "", err
	}
	now := time.Now().UTC()
	stamp := now.Format("20060102-150405")
	select {
	case <-ctx.Done():
		return nil, "", "", ctx.Err()
	default:
	}
	switch job.Format {
	case "md-single":
		return []byte(report.FindingsMarkdownWithIssues(fs, now, issues)), "suncrow-findings-" + stamp + ".md", "text/markdown; charset=utf-8", nil
	case "md-zip":
		path := filepath.Join(stage, "findings.zip")
		if err := buildFindingsEvidenceZip(path, fs, stage, now, issues); err != nil {
			return nil, "", "", err
		}
		raw, err := os.ReadFile(path)
		return raw, "suncrow-findings-" + stamp + ".zip", "application/zip", err
	case "csv":
		return []byte(report.FindingsCSVWithIssues(fs, issues)), "suncrow-findings-" + stamp + ".csv", "text/csv; charset=utf-8", nil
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
		return raw, "suncrow-findings-" + stamp + ".json", "application/json; charset=utf-8", err
	default:
		return nil, "", "", fmt.Errorf("unsupported export format %q", job.Format)
	}
}

func findingExportParams(job *db.ExportJob) (db.FindingFilter, []int64, error) {
	var params findingExportJobParams
	if err := json.Unmarshal(job.Params, &params); err != nil {
		return db.FindingFilter{}, nil, err
	}
	switch params.Scope {
	case "selected":
		return db.FindingFilter{}, params.IDs, nil
	case "all":
		return db.FindingFilter{}, nil, nil
	case "filtered":
		values, err := url.ParseQuery(params.FilterQuery)
		if err != nil {
			return db.FindingFilter{}, nil, err
		}
		return findingFilterFromQuery(values), nil, nil
	default:
		return db.FindingFilter{}, nil, errors.New("invalid export scope")
	}
}
