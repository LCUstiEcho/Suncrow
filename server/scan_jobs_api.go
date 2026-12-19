package server

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

// POST /api/scan/jobs
func (s *Server) createScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		Name                string          `json:"name"`
		ProfileID           int64           `json:"profile_id"`
		CompanyID           int64           `json:"company_id"`
		AssetPlane          string          `json:"asset_plane"`
		NetworkScopeID      *int64          `json:"network_scope_id"`
		TaskID              int64           `json:"task_id"`
		TargetSource        string          `json:"target_source"`
		Scope               json.RawMessage `json:"scope"`
		TargetSourceRef     json.RawMessage `json:"target_source_ref"`
		Options             json.RawMessage `json:"options"`
		NodePlacement       string          `json:"node_placement"`
		PinnedNodeID        *int64          `json:"pinned_node_id"`
		AllowRemoteOverflow bool            `json:"allow_remote_overflow"`
		Start               bool            `json:"start"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	job, err := store.CreateScanJob(db.CreateScanJobReq{
		TaskID:              req.TaskID,
		CompanyID:           req.CompanyID,
		AssetPlane:          req.AssetPlane,
		NetworkScopeID:      req.NetworkScopeID,
		ProfileID:           req.ProfileID,
		Name:                req.Name,
		TargetSource:        req.TargetSource,
		Scope:               req.Scope,
		TargetSourceRef:     req.TargetSourceRef,
		Options:             req.Options,
		NodePlacement:       req.NodePlacement,
		PinnedNodeID:        req.PinnedNodeID,
		AllowRemoteOverflow: req.AllowRemoteOverflow,
		CreatedBy:           "operator",
	})
	if err != nil {
		writeScanValidationErr(w, err)
		return
	}
	if profile, profileErr := store.GetScanProfile(req.ProfileID); profileErr == nil && profile != nil && profile.Name == "http-screenshot" {
		if ids := scanAssetIDsFromRef(req.TargetSourceRef); len(ids) > 0 {
			if err := store.ResetScreenshotAttempts(ids); err != nil {
				log.Printf("[screenshots] reset manual attempt state job=%d: %v", job.ID, err)
			}
		}
	}
	if req.Start {
		job, err = store.StartScanJob(job.ID)
		if err != nil {
			writeScanStateErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

// scanAssetIDsFromRef extracts the optional asset_ids array from a manual
// screenshot target reference without rejecting unrelated job sources.
func scanAssetIDsFromRef(raw json.RawMessage) []int64 {
	if len(raw) == 0 {
		return nil
	}
	var ref struct {
		AssetIDs []int64 `json:"asset_ids"`
	}
	if json.Unmarshal(raw, &ref) != nil {
		return nil
	}
	return ref.AssetIDs
}

// POST /api/scan/jobs/{id}/start
func (s *Server) startScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	job, err := store.StartScanJob(id)
	if err != nil {
		writeScanStateErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// POST /api/scan/jobs/{id}/pause
func (s *Server) pauseScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	if err := store.PauseScanJob(id); err != nil {
		writeScanStateErr(w, err)
		return
	}
	job, _ := store.GetScanJob(id)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// POST /api/scan/jobs/{id}/resume
func (s *Server) resumeScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	if err := store.ResumeScanJob(id); err != nil {
		writeScanStateErr(w, err)
		return
	}
	job, _ := store.GetScanJob(id)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// POST /api/scan/jobs/{id}/cancel
func (s *Server) cancelScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	if err := store.CancelScanJob(id); err != nil {
		writeScanStateErr(w, err)
		return
	}
	job, _ := store.GetScanJob(id)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// DELETE /api/scan/jobs/{id}
func (s *Server) deleteScanJob(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	artifacts, err := store.DeleteScanJob(id)
	if err != nil {
		writeScanStateErr(w, err)
		return
	}
	for _, artifact := range artifacts {
		path, err := s.confineScanArtifactPath(artifact.StoragePath)
		if err != nil {
			log.Printf("[scan] delete job %d artifact %d: %v", id, artifact.ID, err)
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Printf("[scan] delete job %d artifact %d: %v", id, artifact.ID, err)
		}
		_ = os.Remove(path + ".thumb.jpg")
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// GET /api/scan/jobs/{id}/observations
func (s *Server) listScanJobObservations(w http.ResponseWriter, r *http.Request) {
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
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	sinceID, _ := strconv.ParseInt(r.URL.Query().Get("since_id"), 10, 64)
	filter := db.ScanObservationFilter{
		Kind:     r.URL.Query().Get("kind"),
		AssetKey: r.URL.Query().Get("asset_key"),
		Engine:   r.URL.Query().Get("engine"),
		Category: r.URL.Query().Get("category"),
		Query:    r.URL.Query().Get("q"),
		SinceID:  sinceID,
		Limit:    limit,
		Offset:   offset,
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "csv") {
		writeScanObservationsCSV(w, store, id, filter)
		return
	}
	items, total, err := store.ListScanJobObservationsFiltered(id, filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"observations": items, "count": len(items), "total": total})
}

func writeScanObservationsCSV(w http.ResponseWriter, store *db.ScanStore, jobID int64, filter db.ScanObservationFilter) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="scan-job-%d-observations.csv"`, jobID))
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"id", "kind", "asset_key", "engine", "observed_at", "run_id", "record_hash", "data"})
	const pageSize = 500
	const maxRows = 50000
	for offset := 0; offset < maxRows; offset += pageSize {
		page := filter
		page.Limit = pageSize
		page.Offset = offset
		items, total, err := store.ListScanJobObservationsFiltered(jobID, page)
		if err != nil {
			writer.Flush()
			return
		}
		for _, item := range items {
			data, _ := json.Marshal(item["data"])
			observed := ""
			if ts, ok := item["observed_at"].(time.Time); ok {
				observed = ts.UTC().Format(time.RFC3339)
			} else {
				observed = fmt.Sprint(item["observed_at"])
			}
			_ = writer.Write([]string{
				fmt.Sprint(item["id"]),
				fmt.Sprint(item["kind"]),
				fmt.Sprint(item["asset_key"]),
				fmt.Sprint(item["engine"]),
				observed,
				fmt.Sprint(item["run_id"]),
				fmt.Sprint(item["record_hash"]),
				string(data),
			})
		}
		if len(items) < pageSize || offset+len(items) >= total {
			break
		}
	}
	writer.Flush()
}

// GET /api/scan/jobs/{id}/diff?base={baseJobID}&change={type}&field={field}
func (s *Server) diffScanJobAssets(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanJobID(w, r)
	if !ok {
		return
	}
	baseID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("base")), 10, 64)
	if err != nil || baseID <= 0 {
		writeErr(w, http.StatusBadRequest, "base must be a positive scan job id")
		return
	}
	if baseID == id {
		writeErr(w, http.StatusBadRequest, "base must differ from the current scan job")
		return
	}
	if !scanJobExists(w, store, id) {
		return
	}
	baseExists, err := store.ScanJobExists(baseID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !baseExists {
		writeErr(w, http.StatusNotFound, "base scan job not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	change := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("change")))
	if change == "all" {
		change = ""
	}
	if change != "" && change != "added" && change != "changed" && change != "removed" {
		writeErr(w, http.StatusBadRequest, "change must be added, changed or removed")
		return
	}
	field := strings.TrimSpace(r.URL.Query().Get("field"))
	if len(field) > 128 {
		writeErr(w, http.StatusBadRequest, "field is too long")
		return
	}
	diff, err := store.DiffScanJobAssetsFiltered(id, baseID, limit, change, field)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff})
}

// GET /api/scan/jobs/{id}/candidates
func (s *Server) listScanJobCandidates(w http.ResponseWriter, r *http.Request) {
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
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	category := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	if category != "" && !scan.ValidCandidateCategory(category) {
		writeErr(w, http.StatusBadRequest, "invalid candidate category")
		return
	}
	includeDuplicates := r.URL.Query().Get("include_duplicates") == "1"
	items, err := store.ListScanJobCandidatesFiltered(id, limit, category, includeDuplicates)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": items, "count": len(items)})
}

// GET /api/scan/jobs/{id}/artifacts
func (s *Server) listScanJobArtifacts(w http.ResponseWriter, r *http.Request) {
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
	items, err := store.ListScanArtifacts(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": items, "count": len(items)})
}

// GET /api/scan/artifacts/{id}/download
func (s *Server) downloadScanArtifact(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid artifact id")
		return
	}
	a, err := store.GetScanArtifact(id)
	if errors.Is(err, db.ErrScanArtifactNotFound) {
		writeErr(w, http.StatusNotFound, "artifact not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.serveScanArtifactResponse(w, r, a)
}

// serveScanArtifactResponse streams a stored artifact with the shared
// thumbnail, inline and content-disposition semantics. Callers must have
// authorized access to the artifact before calling.
func (s *Server) serveScanArtifactResponse(w http.ResponseWriter, r *http.Request, a *scan.Artifact) {
	path, err := s.confineScanArtifactPath(a.StoragePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	servePath := path
	serveName := a.Filename
	serveType := a.ContentType
	if r.URL.Query().Get("thumb") == "1" && a.Kind == "screenshot" {
		if thumb := path + ".thumb.jpg"; fileExists(thumb) {
			servePath = thumb
			serveName = strings.TrimSuffix(a.Filename, filepath.Ext(a.Filename)) + ".thumb.jpg"
			serveType = "image/jpeg"
		}
	}
	f, err := os.Open(servePath)
	if err != nil {
		writeErr(w, http.StatusNotFound, "artifact file not found")
		return
	}
	defer f.Close()
	if serveType != "" {
		w.Header().Set("Content-Type", serveType)
	}
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" && strings.HasPrefix(strings.ToLower(serveType), "image/") {
		disposition = "inline"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disposition, serveName))
	w.Header().Set("X-Content-SHA256", a.SHA256)
	http.ServeContent(w, r, serveName, a.CreatedAt, f)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (s *Server) confineScanArtifactPath(p string) (string, error) {
	root := filepath.Join(s.dataDir, "scan")
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		// New rows store a data-dir-relative path; older rows are absolute and
		// fall through unchanged.
		p = filepath.Join(s.dataDir, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errors.New("artifact path is outside the scan data directory")
	}
	return abs, nil
}

func writeScanValidationErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrScanProfileNotFound):
		writeErr(w, http.StatusBadRequest, "scan profile not found")
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func writeScanStateErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrScanJobNotFound):
		writeErr(w, http.StatusNotFound, "scan job not found")
	case errors.Is(err, db.ErrScanJobState):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusConflict, err.Error())
	}
}

// POST /api/scan/templates
func (s *Server) createScanTemplate(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Definition  json.RawMessage `json:"definition"`
		Enabled     *bool           `json:"enabled"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	p, err := store.CreateScanProfile(db.CreateScanProfileReq{
		Name: req.Name, Description: req.Description, Definition: req.Definition, Enabled: enabled,
	})
	if err != nil {
		writeScanValidationErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"template": p})
}

// GET /api/scan/templates
func (s *Server) listScanTemplates(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	items, err := store.ListScanProfiles()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": items, "count": len(items)})
}

// GET /api/scan/engine-packs
func (s *Server) listScanEnginePacks(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	items, err := store.ListScanEnginePacks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"engine_packs": items, "count": len(items)})
}
