package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/db"
)

type scanScheduleBody struct {
	Name                string          `json:"name"`
	ProfileID           int64           `json:"profile_id"`
	CompanyID           int64           `json:"company_id"`
	Scope               json.RawMessage `json:"scope"`
	AssetPlane          string          `json:"asset_plane"`
	NetworkScopeID      *int64          `json:"network_scope_id"`
	NodePlacement       string          `json:"node_placement"`
	PinnedNodeID        *int64          `json:"pinned_node_id"`
	AllowRemoteOverflow bool            `json:"allow_remote_overflow"`
	CronExpr            string          `json:"cron_expr"`
	Timezone            string          `json:"timezone"`
	Enabled             *bool           `json:"enabled"`
	GraceSeconds        int             `json:"grace_seconds"`
	MissedPolicy        string          `json:"missed_policy"`
	OverlapPolicy       string          `json:"overlap_policy"`
	MaxRuntimeSeconds   int             `json:"max_runtime_seconds"`
}

func (b scanScheduleBody) req(createdBy string) db.CreateScanScheduleReq {
	return db.CreateScanScheduleReq{
		Name: b.Name, ProfileID: b.ProfileID, CompanyID: b.CompanyID,
		Scope: b.Scope, AssetPlane: b.AssetPlane, NetworkScopeID: b.NetworkScopeID,
		NodePlacement: b.NodePlacement, PinnedNodeID: b.PinnedNodeID,
		AllowRemoteOverflow: b.AllowRemoteOverflow, CronExpr: b.CronExpr,
		Timezone: b.Timezone, GraceSeconds: b.GraceSeconds,
		MissedPolicy: b.MissedPolicy, OverlapPolicy: b.OverlapPolicy,
		MaxRuntimeSeconds: b.MaxRuntimeSeconds, CreatedBy: createdBy, UpdatedBy: createdBy,
	}
}

// GET /api/scan/schedules
func (s *Server) listScanSchedules(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, _ := strconv.ParseInt(r.URL.Query().Get("company_id"), 10, 64)
	items, err := store.ListScanSchedules(companyID, r.URL.Query().Get("include_deleted") == "1")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": items, "count": len(items)})
}

// POST /api/scan/schedules
func (s *Server) createScanSchedule(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body scanScheduleBody
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	req := body.req("operator")
	req.Enabled = body.Enabled == nil || *body.Enabled
	sc, err := store.CreateScanSchedule(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"schedule": sc})
}

// GET /api/scan/schedules/{id}
func (s *Server) getScanSchedule(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	sc, err := store.GetScanSchedule(id)
	if errors.Is(err, db.ErrScanScheduleNotFound) {
		writeErr(w, http.StatusNotFound, "scan schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": sc})
}

// PATCH /api/scan/schedules/{id}
func (s *Server) patchScanSchedule(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	var body scanScheduleBody
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	sc, err := store.UpdateScanSchedule(id, body.req("operator"))
	if errors.Is(err, db.ErrScanScheduleNotFound) {
		writeErr(w, http.StatusNotFound, "scan schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": sc})
}

// DELETE /api/scan/schedules/{id}
func (s *Server) deleteScanSchedule(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	if err := store.DeleteScanSchedule(id); err != nil {
		if errors.Is(err, db.ErrScanScheduleNotFound) {
			writeErr(w, http.StatusNotFound, "scan schedule not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// POST /api/scan/schedules/{id}/run-now
func (s *Server) runScanScheduleNow(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	job, err := store.RunScanScheduleNow(id, "operator")
	if errors.Is(err, db.ErrScanScheduleNotFound) {
		writeErr(w, http.StatusNotFound, "scan schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

// POST /api/scan/schedules/{id}/pause
func (s *Server) pauseScanSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScanSchedulePaused(w, r, true)
}

// POST /api/scan/schedules/{id}/resume
func (s *Server) resumeScanSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScanSchedulePaused(w, r, false)
}

func (s *Server) setScanSchedulePaused(w http.ResponseWriter, r *http.Request, paused bool) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	sc, err := store.SetScanSchedulePaused(id, paused, "operator")
	if errors.Is(err, db.ErrScanScheduleNotFound) {
		writeErr(w, http.StatusNotFound, "scan schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": sc})
}

// GET /api/scan/schedules/{id}/runs
func (s *Server) listScanScheduleRuns(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "schedule")
	if !ok {
		return
	}
	if _, err := store.GetScanSchedule(id); errors.Is(err, db.ErrScanScheduleNotFound) {
		writeErr(w, http.StatusNotFound, "scan schedule not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := store.ListScanScheduleRuns(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "count": len(runs)})
}

func scanPathID(w http.ResponseWriter, r *http.Request, key, label string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(key), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid "+label+" id")
		return 0, false
	}
	return id, true
}
