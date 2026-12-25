package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

// GET /api/scan/nodes
func (s *Server) listScanNodes(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	items, err := store.ListScanNodes(r.URL.Query().Get("include_deleted") == "1")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.enrichScanNodes(items)
	stats, _ := store.ScanNodeStats()
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes": items, "count": len(items), "stats": stats,
		"auto_upgrade": s.scanAutoUpgradeConfig(store),
	})
}

// GET /api/scan/nodes/{id}
func (s *Server) getScanNode(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	node, err := store.GetScanNode(id)
	if errors.Is(err, db.ErrScanNodeNotFound) {
		writeErr(w, http.StatusNotFound, "scan node not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.enrichOneScanNode(node)
	events, err := store.ListScanNodeEvents(id, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": node, "events": events})
}

// GET /api/scan/nodes/{id}/events
func (s *Server) listScanNodeEvents(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	if _, err := store.GetScanNode(id); errors.Is(err, db.ErrScanNodeNotFound) {
		writeErr(w, http.StatusNotFound, "scan node not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := store.ListScanNodeEvents(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "count": len(events)})
}

// PUT /api/scan/nodes/{id}/labels
func (s *Server) updateScanNodeLabels(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	var req struct {
		Labels json.RawMessage `json:"labels"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if len(req.Labels) == 0 || len(req.Labels) > 4096 {
		writeErr(w, http.StatusBadRequest, "labels must be a JSON object of at most 4096 bytes")
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(req.Labels, &fields); err != nil || fields == nil {
		writeErr(w, http.StatusBadRequest, "labels must be a JSON object")
		return
	}
	if raw, ok := fields["egress"]; ok {
		var label string
		if err := json.Unmarshal(raw, &label); err != nil {
			writeErr(w, http.StatusBadRequest, "labels.egress must be a string")
			return
		}
		if scan.NodeEgressLabel(req.Labels) != strings.ToLower(strings.TrimSpace(label)) {
			writeErr(w, http.StatusBadRequest, "labels.egress must match [a-z0-9._-]{1,64}")
			return
		}
	}
	node, err := store.UpdateScanNodeLabels(id, req.Labels, "operator labels update")
	switch {
	case errors.Is(err, db.ErrScanNodeNotFound):
		writeErr(w, http.StatusNotFound, "scan node not found")
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

// PATCH /api/scan/nodes/{id}
func (s *Server) renameScanNode(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	node, err := store.RenameScanNode(id, req.Name, "operator renamed node")
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"node": node})
	case errors.Is(err, db.ErrScanNodeNotFound):
		writeErr(w, http.StatusNotFound, "scan node not found")
	case errors.Is(err, db.ErrScanNodeNameInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrScanNodeLocalProtected):
		writeErr(w, http.StatusConflict, "local_node_protected")
	case errors.Is(err, db.ErrScanNodeNameConflict):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) setScanNodeDesired(w http.ResponseWriter, r *http.Request, desired, event string) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	if err := store.SetScanNodeDesiredState(id, desired, event, "operator "+event); err != nil {
		switch {
		case errors.Is(err, db.ErrScanNodeNotFound):
			writeErr(w, http.StatusNotFound, "scan node not found")
		default:
			writeErr(w, http.StatusConflict, err.Error())
		}
		return
	}
	node, _ := store.GetScanNode(id)
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

func (s *Server) disableScanNode(w http.ResponseWriter, r *http.Request) {
	s.setScanNodeDesired(w, r, scan.NodeDesiredDisabled, "disabled")
}

func (s *Server) enableScanNode(w http.ResponseWriter, r *http.Request) {
	s.setScanNodeDesired(w, r, scan.NodeDesiredActive, "enabled")
}

func (s *Server) drainScanNode(w http.ResponseWriter, r *http.Request) {
	s.setScanNodeDesired(w, r, scan.NodeDesiredDraining, "drain_started")
}

func (s *Server) maintainScanNode(w http.ResponseWriter, r *http.Request) {
	s.setScanNodeDesired(w, r, scan.NodeDesiredMaintenance, "maintenance_started")
}

func (s *Server) resumeScanNode(w http.ResponseWriter, r *http.Request) {
	s.setScanNodeDesired(w, r, scan.NodeDesiredActive, "maintenance_finished")
}

// POST /api/scan/nodes/{id}/rotate-token
func (s *Server) rotateScanNodeToken(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	token, err := store.RotateScanNodeToken(id, "operator token rotation")
	if err != nil {
		switch {
		case errors.Is(err, db.ErrScanNodeNotFound):
			writeErr(w, http.StatusNotFound, "scan node not found")
		case err.Error() == "local_node_protected":
			writeErr(w, http.StatusConflict, "local_node_protected")
		default:
			writeErr(w, http.StatusConflict, err.Error())
		}
		return
	}
	node, _ := store.GetScanNode(id)
	writeJSON(w, http.StatusOK, map[string]any{"node_token": token, "node": node})
}

// POST /api/scan/nodes/{id}/decommission
func (s *Server) decommissionScanNode(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "node")
	if !ok {
		return
	}
	if err := store.DecommissionScanNode(id, "operator decommission"); err != nil {
		if errors.Is(err, db.ErrScanNodeNotFound) {
			writeErr(w, http.StatusNotFound, "scan node not found")
			return
		}
		if err.Error() == "local_node_protected" {
			writeErr(w, http.StatusConflict, "local_node_protected")
			return
		}
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// POST /api/scan/node-registration-tokens
func (s *Server) createScanRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var req struct {
		NameHint   string          `json:"name_hint"`
		Labels     json.RawMessage `json:"labels"`
		TTLSeconds int             `json:"ttl_seconds"`
		MaxUses    int             `json:"max_uses"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if req.TTLSeconds <= 0 {
		ttl = 15 * time.Minute
	}
	if ttl > time.Hour {
		writeErr(w, http.StatusBadRequest, "ttl_seconds must be at most 3600")
		return
	}
	token, rt, err := store.CreateRegistrationToken(req.NameHint, req.Labels, ttl, req.MaxUses, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "registration_token": rt})
}

// GET /api/scan/node-registration-tokens
func (s *Server) listScanRegistrationTokens(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListRegistrationTokens(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": items, "count": len(items)})
}

// GET /api/scan/node-registration-tokens/{id}
func (s *Server) getScanRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "registration token")
	if !ok {
		return
	}
	rt, err := store.GetRegistrationToken(id)
	if errors.Is(err, db.ErrScanRegistrationToken) {
		writeErr(w, http.StatusNotFound, "registration token not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registration_token": rt})
}

// POST /api/scan/node-registration-tokens/{id}/revoke
func (s *Server) revokeScanRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "registration token")
	if !ok {
		return
	}
	if err := store.RevokeRegistrationToken(id); err != nil {
		if errors.Is(err, db.ErrScanRegistrationToken) {
			writeErr(w, http.StatusNotFound, "registration token is already used or revoked")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// DELETE /api/scan/node-registration-tokens/{id}
func (s *Server) deleteScanRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanPathID(w, r, "id", "registration token")
	if !ok {
		return
	}
	if err := store.DeleteRegistrationToken(id); err != nil {
		switch {
		case errors.Is(err, db.ErrScanRegistrationTokenActive):
			writeErr(w, http.StatusConflict, "registration token is still active; revoke it first")
		case errors.Is(err, db.ErrScanRegistrationToken):
			writeErr(w, http.StatusNotFound, "registration token not found")
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// POST /api/scan/node-registration-tokens/purge
func (s *Server) purgeScanRegistrationTokens(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	deleted, err := store.PurgeInactiveRegistrationTokens()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}
