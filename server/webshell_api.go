package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

type webshellProbeBody struct {
	TaskID int64 `json:"task_id"`
}

type webshellConnectionBody struct {
	CompanyID         int64           `json:"company_id"`
	AssetID           *int64          `json:"asset_id"`
	Transport         string          `json:"transport"`
	Name              string          `json:"name"`
	URL               string          `json:"url"`
	ShellType         string          `json:"shell_type"`
	AuthParam         string          `json:"auth_param"`
	CmdParam          string          `json:"cmd_param"`
	Secret            json.RawMessage `json:"secret"`
	Encoding          string          `json:"encoding"`
	TargetOS          string          `json:"target_os"`
	CWD               string          `json:"cwd"`
	TLSMode           string          `json:"tls_mode"`
	TLSFingerprint    string          `json:"tls_fingerprint"`
	AllowUnlistedPort bool            `json:"allow_unlisted_port"`
}

type webshellConnectionPatch struct {
	AssetID           *int64          `json:"asset_id"`
	Transport         *string         `json:"transport"`
	Name              *string         `json:"name"`
	URL               *string         `json:"url"`
	ShellType         *string         `json:"shell_type"`
	AuthParam         *string         `json:"auth_param"`
	CmdParam          *string         `json:"cmd_param"`
	Secret            json.RawMessage `json:"secret"`
	Encoding          *string         `json:"encoding"`
	TargetOS          *string         `json:"target_os"`
	CWD               *string         `json:"cwd"`
	TLSMode           *string         `json:"tls_mode"`
	TLSFingerprint    *string         `json:"tls_fingerprint"`
	AllowUnlistedPort *bool           `json:"allow_unlisted_port"`
}

func webshellAuditView(c *db.WebShellConnection) map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{
		"id":                  c.ID,
		"company_id":          c.CompanyID,
		"asset_id":            c.AssetID,
		"transport":           c.Transport,
		"name":                c.Name,
		"url":                 c.URL,
		"shell_type":          c.ShellType,
		"encoding":            c.Encoding,
		"target_os":           c.TargetOS,
		"tls_mode":            c.TLSMode,
		"tls_fingerprint":     c.TLSFingerprint,
		"allow_unlisted_port": c.AllowUnlistedPort,
		"status":              c.Status,
		"secret_set":          c.SecretSet,
	}
}

func webshellCreateInput(in webshellConnectionBody) db.WebShellConnectionInput {
	assetID := int64(0)
	if in.AssetID != nil {
		assetID = *in.AssetID
	}
	return db.WebShellConnectionInput{
		CompanyID:         in.CompanyID,
		AssetID:           assetID,
		Transport:         in.Transport,
		Name:              in.Name,
		URL:               in.URL,
		ShellType:         in.ShellType,
		AuthParam:         in.AuthParam,
		CmdParam:          in.CmdParam,
		Secret:            in.Secret,
		Encoding:          in.Encoding,
		TargetOS:          in.TargetOS,
		CWD:               in.CWD,
		TLSMode:           in.TLSMode,
		TLSFingerprint:    in.TLSFingerprint,
		AllowUnlistedPort: in.AllowUnlistedPort,
	}
}

func webshellUpdateInput(in webshellConnectionPatch) db.WebShellConnectionUpdate {
	return db.WebShellConnectionUpdate{
		AssetID:           in.AssetID,
		Transport:         in.Transport,
		Name:              in.Name,
		URL:               in.URL,
		ShellType:         in.ShellType,
		AuthParam:         in.AuthParam,
		CmdParam:          in.CmdParam,
		Secret:            in.Secret,
		Encoding:          in.Encoding,
		TargetOS:          in.TargetOS,
		CWD:               in.CWD,
		TLSMode:           in.TLSMode,
		TLSFingerprint:    in.TLSFingerprint,
		AllowUnlistedPort: in.AllowUnlistedPort,
	}
}

// GET /api/webshell/connections
func (s *Server) listWebShellConnections(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) {
		return
	}
	company := accessQueryInt64(r, "company")
	if company == 0 {
		company = accessQueryInt64(r, "company_id")
	}
	items, err := s.accessDB().ListWebShellConnections(r.Context(), db.WebShellConnectionFilter{
		CompanyID: company,
		Status:    strings.TrimSpace(r.URL.Query().Get("status")),
		Query:     strings.TrimSpace(r.URL.Query().Get("q")),
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": items, "count": len(items)})
}

// POST /api/webshell/connections
func (s *Server) createWebShellConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) || !s.accessWritable(w, cfg) {
		return
	}
	var in webshellConnectionBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	isAdmin := s.accessIsSystemAdmin(r)
	if !isAdmin {
		if strings.EqualFold(in.Transport, "task_egress") {
			writeErr(w, http.StatusForbidden, "task_egress connections require SystemAdmin")
			return
		}
		if strings.EqualFold(in.TLSMode, "insecure") {
			writeErr(w, http.StatusForbidden, "tls_mode=insecure requires SystemAdmin")
			return
		}
		if in.AllowUnlistedPort {
			writeErr(w, http.StatusForbidden, "allow_unlisted_port requires SystemAdmin")
			return
		}
	}
	_, actor := s.accessActor(r)
	item, err := s.accessDB().CreateWebShellConnection(r.Context(), webshellCreateInput(in), actor, cfg.TaskEgressEnabled)
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		AssetID:   item.AssetID,
		Action:    "webshell.connection.created",
		Target:    item.Name,
		After:     webshellAuditView(item),
	})
	writeJSON(w, http.StatusCreated, item)
}

// GET /api/webshell/connections/{id}
func (s *Server) getWebShellConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) {
		return
	}
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid connection id")
		return
	}
	item, err := s.accessDB().GetWebShellConnection(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// PATCH /api/webshell/connections/{id}
func (s *Server) updateWebShellConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) || !s.accessWritable(w, cfg) {
		return
	}
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid connection id")
		return
	}
	var in webshellConnectionPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	current, err := s.accessDB().GetWebShellConnection(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	isAdmin := s.accessIsSystemAdmin(r)
	if !isAdmin {
		if in.Transport != nil && strings.EqualFold(*in.Transport, "task_egress") && current.Transport != "task_egress" {
			writeErr(w, http.StatusForbidden, "task_egress connections require SystemAdmin")
			return
		}
		if current.Transport == "task_egress" && in.Transport != nil && !strings.EqualFold(*in.Transport, "task_egress") {
			writeErr(w, http.StatusForbidden, "changing a task_egress connection requires SystemAdmin")
			return
		}
		if current.Transport == "task_egress" && (in.URL != nil || in.AssetID != nil) {
			writeErr(w, http.StatusForbidden, "editing a task_egress connection requires SystemAdmin")
			return
		}
		if in.TLSMode != nil && strings.EqualFold(*in.TLSMode, "insecure") && current.TLSMode != "insecure" {
			writeErr(w, http.StatusForbidden, "tls_mode=insecure requires SystemAdmin")
			return
		}
		if in.AllowUnlistedPort != nil && *in.AllowUnlistedPort && !current.AllowUnlistedPort {
			writeErr(w, http.StatusForbidden, "allow_unlisted_port requires SystemAdmin")
			return
		}
	}
	item, err := s.accessDB().UpdateWebShellConnection(r.Context(), id, webshellUpdateInput(in), cfg.TaskEgressEnabled)
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		AssetID:   item.AssetID,
		Action:    "webshell.connection.updated",
		Target:    item.Name,
		Before:    webshellAuditView(current),
		After:     webshellAuditView(item),
	})
	writeJSON(w, http.StatusOK, item)
}

// DELETE /api/webshell/connections/{id} revokes; history is retained.
func (s *Server) revokeWebShellConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) || !s.accessWritable(w, cfg) {
		return
	}
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid connection id")
		return
	}
	_, actor := s.accessActor(r)
	item, err := s.accessDB().RevokeWebShellConnection(r.Context(), id, actor)
	if err != nil {
		if errors.Is(err, db.ErrWebShellConnectionInvalid) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		AssetID:   item.AssetID,
		Action:    "webshell.connection.revoked",
		Target:    item.Name,
		After:     webshellAuditView(item),
	})
	writeJSON(w, http.StatusOK, item)
}

// POST /api/webshell/connections/{id}/probe
// Probe is a task-scoped read of the target identity; it creates or refreshes
// the WebShell session but never an action.
func (s *Server) probeWebShellConnection(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok || !s.accessReadable(w, r, cfg) || !s.accessWritable(w, cfg) {
		return
	}
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid connection id")
		return
	}
	var in webshellProbeBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	svc, _, err := s.accessPlane()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	userID, actor := s.accessActor(r)
	var uid *int64
	if userID > 0 {
		uid = &userID
	}
	out, err := svc.Probe(r.Context(), id, in.TaskID, actor, uid)
	if err != nil {
		writeAccessServiceError(w, err)
		return
	}
	companyID := out.Session.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID:       &companyID,
		AssetID:         out.Session.AssetID,
		PostexSessionID: &out.Session.ID,
		Action:          "webshell.connection.probed",
		Target:          out.Session.TargetHost,
		After: map[string]any{
			"target_os": out.Probe.TargetOS,
			"bytes":     out.Probe.Bytes,
			"duration":  out.Probe.DurationMS,
		},
		NetworkPath: "direct",
	})
	writeJSON(w, http.StatusOK, out)
}
