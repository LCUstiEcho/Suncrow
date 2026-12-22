package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const (
	defaultScanJobPageSize = 50
	maxScanJobPageSize     = 200
)

func (s *Server) scanStore() *db.ScanStore {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	return s.m.pg.Scans()
}

// GET /api/scan/jobs
func (s *Server) listScanJobs(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	filter, err := parseScanJobFilter(r.URL.Query())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	jobs, total, err := store.ListScanJobs(filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ids := make([]int64, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.ID)
	}
	progress, err := store.ScanJobProgress(ids)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs": jobs, "count": len(jobs), "total": total, "progress": progress,
	})
}

// GET /api/scan/jobs/{id}
func (s *Server) getScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	job, err := store.GetScanJob(id)
	if errors.Is(err, db.ErrScanJobNotFound) {
		writeErr(w, http.StatusNotFound, "scan job not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	steps, err := store.ListScanJobSteps(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items, err := store.ListScanJobWorkItems(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nodesByJob, err := store.ScanJobNodes([]int64{id})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nodes := nodesByJob[id]
	if nodes == nil {
		nodes = []scan.JobNodeUsage{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job":        job,
		"steps":      steps,
		"work_items": items,
		"nodes":      nodes,
	})
}

// GET /api/scan/jobs/{id}/steps
func (s *Server) listScanJobSteps(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	if !scanJobExists(w, store, id) {
		return
	}
	steps, err := store.ListScanJobSteps(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps})
}

// GET /api/scan/jobs/{id}/work-items
func (s *Server) listScanJobWorkItems(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	if !scanJobExists(w, store, id) {
		return
	}
	items, err := store.ListScanJobWorkItems(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"work_items": items})
}

func scanJobID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid scan job id")
		return 0, false
	}
	return id, true
}

func scanJobExists(w http.ResponseWriter, store *db.ScanStore, id int64) bool {
	exists, err := store.ScanJobExists(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if !exists {
		writeErr(w, http.StatusNotFound, "scan job not found")
		return false
	}
	return true
}

func parseScanJobFilter(q url.Values) (scan.JobFilter, error) {
	filter := scan.JobFilter{Limit: defaultScanJobPageSize}

	if v := strings.TrimSpace(q.Get("status")); v != "" {
		if !scan.ValidJobStatus(v) {
			return filter, fmt.Errorf("invalid status %q", v)
		}
		filter.Status = v
	}
	if v := strings.TrimSpace(q.Get("origin")); v != "" {
		if !scan.ValidOrigin(v) {
			return filter, fmt.Errorf("origin must be manual or schedule")
		}
		filter.Origin = v
	}
	if v := strings.TrimSpace(q.Get("target_source")); v != "" {
		if !scan.ValidTargetSource(v) {
			return filter, fmt.Errorf("invalid target_source %q", v)
		}
		filter.TargetSource = v
	}
	if v := strings.TrimSpace(q.Get("node_placement")); v != "" {
		if !scan.ValidNodePlacement(v) {
			return filter, fmt.Errorf("invalid node_placement %q", v)
		}
		filter.NodePlacement = v
	}
	if v := strings.TrimSpace(q.Get("asset_plane")); v != "" {
		if !scan.ValidScanAssetPlane(v) {
			return filter, fmt.Errorf("invalid asset_plane %q", v)
		}
		filter.AssetPlane = v
	}

	var err error
	if filter.NodeID, err = optionalPositiveInt64(q, "node_id"); err != nil {
		return filter, err
	}
	if filter.ScheduleID, err = optionalPositiveInt64(q, "schedule_id"); err != nil {
		return filter, err
	}
	if filter.CompanyID, err = optionalPositiveInt64(q, "company_id"); err != nil {
		return filter, err
	}
	if filter.TaskID, err = optionalPositiveInt64(q, "task_id"); err != nil {
		return filter, err
	}
	if filter.NetworkScopeID, err = optionalPositiveInt64(q, "network_scope_id"); err != nil {
		return filter, err
	}

	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		filter.Limit, err = strconv.Atoi(v)
		if err != nil || filter.Limit <= 0 {
			return filter, fmt.Errorf("limit must be a positive integer")
		}
		if filter.Limit > maxScanJobPageSize {
			filter.Limit = maxScanJobPageSize
		}
	}
	if v := strings.TrimSpace(q.Get("offset")); v != "" {
		filter.Offset, err = strconv.Atoi(v)
		if err != nil || filter.Offset < 0 {
			return filter, fmt.Errorf("offset must be a non-negative integer")
		}
	}
	return filter, nil
}

func optionalPositiveInt64(q url.Values, key string) (int64, error) {
	v := strings.TrimSpace(q.Get(key))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return n, nil
}
