package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	upgradeDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	upgradeImagePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,299}$`)
)

// enrichScanNodes attaches computed health and the newest command. Node rows
// stay pure database state; these fields never round-trip into scan_nodes.
func (s *Server) enrichScanNodes(items []scan.Node) {
	if len(items) == 0 {
		return
	}
	store := s.scanStore()
	if store == nil {
		for i := range items {
			health := scan.EvaluateNodeHealth(&items[i], BuildVersion)
			s.applyScanNodeEndpointHealth(&items[i], &health)
			items[i].Health = &health
		}
		return
	}
	ids := make([]int64, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}
	commands, err := store.LatestScanNodeCommands(ids)
	if err != nil {
		commands = nil
	}
	workloads, err := store.ScanNodeWorkloads(ids)
	if err != nil {
		workloads = nil
	}
	for i := range items {
		health := scan.EvaluateNodeHealth(&items[i], BuildVersion)
		s.applyScanNodeEndpointHealth(&items[i], &health)
		items[i].Health = &health
		workload := workloads[items[i].ID]
		items[i].Workload = &workload
		if cmd, ok := commands[items[i].ID]; ok {
			copy := cmd
			items[i].LastCommand = &copy
		}
	}
}

func (s *Server) enrichOneScanNode(node *scan.Node) {
	if node == nil {
		return
	}
	health := scan.EvaluateNodeHealth(node, BuildVersion)
	s.applyScanNodeEndpointHealth(node, &health)
	node.Health = &health
	if store := s.scanStore(); store != nil {
		if workloads, err := store.ScanNodeWorkloads([]int64{node.ID}); err == nil {
			workload := workloads[node.ID]
			node.Workload = &workload
		}
		if commands, err := store.ListScanNodeCommands(node.ID, 1); err == nil && len(commands) > 0 {
			cmd := commands[0]
			node.LastCommand = &cmd
		}
	}
}

// applyScanNodeEndpointHealth compares the node's reported control-plane URL
// with the explicitly configured migration target. A node that has not
// reported an endpoint yet (older build) is not marked as drifting; the UI
// shows "not reported" instead.
func (s *Server) applyScanNodeEndpointHealth(node *scan.Node, health *scan.NodeHealth) {
	if node == nil || health == nil || node.Kind == scan.NodeKindLocal {
		return
	}
	expected := strings.TrimRight(s.scanControlPlaneAdvert(), "/")
	health.ExpectedControlPlaneURL = expected
	reported := strings.TrimRight(strings.TrimSpace(node.ControlPlaneURL), "/")
	if expected != "" && reported != "" {
		health.ControlPlaneDrift = reported != expected
	}
}

// POST /api/scan/nodes/{id}/upgrade
func (s *Server) upgradeScanNode(w http.ResponseWriter, r *http.Request) {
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
		TargetVersion string `json:"target_version"`
		Image         string `json:"image"`
		ImageDigest   string `json:"image_digest"`
	}
	if err := decode(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	target := strings.TrimSpace(req.TargetVersion)
	if target == "" {
		target = strings.TrimSpace(BuildVersion)
	}
	image := strings.TrimSpace(req.Image)
	if image == "" {
		image = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_UPGRADE_IMAGE"))
	}
	digest := strings.TrimSpace(req.ImageDigest)
	if digest == "" {
		digest = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_UPGRADE_DIGEST"))
	}
	if len(target) > 128 {
		writeErr(w, http.StatusBadRequest, "target_version is too long")
		return
	}
	if image == "" || digest == "" {
		writeErr(w, http.StatusConflict, "upgrade_not_configured: set SUNCROW_SCAN_NODE_UPGRADE_IMAGE and SUNCROW_SCAN_NODE_UPGRADE_DIGEST, or pass image and image_digest")
		return
	}
	if !upgradeImagePattern.MatchString(image) || strings.Contains(image, "@") {
		writeErr(w, http.StatusBadRequest, "image must be a repository with an optional tag, without whitespace or a digest")
		return
	}
	if !upgradeDigestPattern.MatchString(digest) {
		writeErr(w, http.StatusBadRequest, "image_digest must be sha256:<64 lowercase hex>")
		return
	}
	operator := strings.TrimSpace(s.approver(r))
	if operator == "" {
		operator = "operator"
	}
	cmd, created, err := store.QueueScanNodeUpgrade(id, target, image, digest, operator)
	switch {
	case errors.Is(err, db.ErrScanNodeUpgradeLocal):
		writeErr(w, http.StatusConflict, "local_node_managed_by_deploy: run ./update.sh on the control-plane host")
		return
	case errors.Is(err, db.ErrScanNodeUpgradeInProgress):
		writeErr(w, http.StatusConflict, "upgrade_in_progress")
		return
	case errors.Is(err, db.ErrScanNodeNotFound):
		writeErr(w, http.StatusNotFound, "scan node not found")
		return
	case err != nil:
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	node, _ := store.GetScanNode(id)
	s.enrichOneScanNode(node)
	writeJSON(w, http.StatusOK, map[string]any{
		"node": node, "command": cmd, "created": created,
	})
}

// GET /api/scan/nodes/{id}/commands
func (s *Server) listScanNodeCommands(w http.ResponseWriter, r *http.Request) {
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
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "limit must be an integer")
			return
		}
		limit = n
	}
	items, err := store.ListScanNodeCommands(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": items, "count": len(items)})
}

// POST /api/scan-node/v1/commands/{id}/result
func (s *Server) scanNodeCommandResult(w http.ResponseWriter, r *http.Request) {
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	store := s.scanStore()
	id, ok := scanPathID(w, r, "id", "command")
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	cmd, err := store.CompleteScanNodeCommand(node.ID, id, strings.TrimSpace(req.Status), strings.TrimSpace(req.Error))
	switch {
	case errors.Is(err, db.ErrScanNodeCommandNotFound):
		writeErr(w, http.StatusNotFound, "scan node command not found")
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"command": cmd})
}
