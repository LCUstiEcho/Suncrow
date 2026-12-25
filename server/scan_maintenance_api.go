package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

type scanMaintenanceBody struct {
	Enabled             *bool   `json:"enabled"`
	CronExpr            *string `json:"cron_expr"`
	Timezone            *string `json:"timezone"`
	NodePlacement       *string `json:"node_placement"`
	PinnedNodeID        *int64  `json:"pinned_node_id"`
	AllowRemoteOverflow *bool   `json:"allow_remote_overflow"`
}

// GET /api/scan/maintenance-schedules
func (s *Server) listScanMaintenanceSchedules(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	items, err := store.ListScanMaintenanceSchedules()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": items, "count": len(items)})
}

// PATCH /api/scan/maintenance-schedules/{key}
func (s *Server) patchScanMaintenanceSchedule(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body scanMaintenanceBody
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	item, err := store.UpdateScanMaintenanceSchedule(strings.TrimSpace(r.PathValue("key")), db.UpdateScanMaintenanceReq{
		Enabled:             body.Enabled,
		CronExpr:            body.CronExpr,
		Timezone:            body.Timezone,
		NodePlacement:       body.NodePlacement,
		PinnedNodeID:        body.PinnedNodeID,
		AllowRemoteOverflow: body.AllowRemoteOverflow,
		UpdatedBy:           "operator",
	})
	if errors.Is(err, db.ErrScanMaintenanceNotFound) {
		writeErr(w, http.StatusNotFound, "maintenance schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": item})
}

// POST /api/scan/maintenance-schedules/{key}/run-now
func (s *Server) runScanMaintenanceNow(w http.ResponseWriter, r *http.Request) {
	result, err := s.triggerScanMaintenance(strings.TrimSpace(r.PathValue("key")))
	if errors.Is(err, db.ErrScanMaintenanceNotFound) {
		writeErr(w, http.StatusNotFound, "maintenance schedule not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}
