package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/postex"
)

type c2ProviderBody struct {
	Name           string          `json:"name"`
	CompanyID      int64           `json:"company_id"`
	Endpoint       string          `json:"endpoint"`
	TLSMode        string          `json:"tls_mode"`
	TLSFingerprint string          `json:"tls_fingerprint"`
	Credential     json.RawMessage `json:"credential"`
}

type c2ProviderPatch struct {
	Name           *string         `json:"name"`
	Endpoint       *string         `json:"endpoint"`
	TLSMode        *string         `json:"tls_mode"`
	TLSFingerprint *string         `json:"tls_fingerprint"`
	Credential     json.RawMessage `json:"credential"`
}

func c2ProviderAuditView(p *db.C2Provider) map[string]any {
	if p == nil {
		return nil
	}
	return map[string]any{
		"id":              p.ID,
		"name":            p.Name,
		"kind":            p.Kind,
		"company_id":      p.CompanyID,
		"endpoint":        p.Endpoint,
		"credential_set":  p.CredentialSet,
		"tls_mode":        p.TLSMode,
		"tls_fingerprint": p.TLSFingerprint,
		"status":          p.Status,
		"version":         p.Version,
	}
}

// GET /api/c2/providers
func (s *Server) listC2Providers(w http.ResponseWriter, r *http.Request) {
	company := accessQueryInt64(r, "company")
	if company == 0 {
		company = accessQueryInt64(r, "company_id")
	}
	items, err := s.accessDB().ListC2Providers(r.Context(), db.C2ProviderFilter{
		CompanyID: company,
		Status:    strings.TrimSpace(r.URL.Query().Get("status")),
		Query:     strings.TrimSpace(r.URL.Query().Get("q")),
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": items, "count": len(items)})
}

// POST /api/c2/providers
func (s *Server) createC2Provider(w http.ResponseWriter, r *http.Request) {
	var in c2ProviderBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	_, actor := s.accessActor(r)
	item, err := s.accessDB().CreateC2Provider(r.Context(), db.C2ProviderInput{
		Name:           in.Name,
		CompanyID:      in.CompanyID,
		Endpoint:       in.Endpoint,
		TLSMode:        in.TLSMode,
		TLSFingerprint: in.TLSFingerprint,
		Credential:     in.Credential,
	}, actor)
	if err != nil {
		if errors.Is(err, db.ErrC2ProviderInvalid) && strings.Contains(err.Error(), "already exists") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.created",
		Target:    item.Name,
		After:     c2ProviderAuditView(item),
	})
	writeJSON(w, http.StatusCreated, item)
}

// GET /api/c2/providers/{id}
func (s *Server) getC2Provider(w http.ResponseWriter, r *http.Request) {
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid C2 provider id")
		return
	}
	item, err := s.accessDB().GetC2Provider(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// PATCH /api/c2/providers/{id}
func (s *Server) updateC2Provider(w http.ResponseWriter, r *http.Request) {
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid C2 provider id")
		return
	}
	var in c2ProviderPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	current, err := s.accessDB().GetC2Provider(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	item, err := s.accessDB().UpdateC2Provider(r.Context(), id, db.C2ProviderUpdate{
		Name:           in.Name,
		Endpoint:       in.Endpoint,
		TLSMode:        in.TLSMode,
		TLSFingerprint: in.TLSFingerprint,
		Credential:     in.Credential,
	})
	if err != nil {
		if errors.Is(err, db.ErrC2ProviderInvalid) && strings.Contains(err.Error(), "already exists") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.updated",
		Target:    item.Name,
		Before:    c2ProviderAuditView(current),
		After:     c2ProviderAuditView(item),
	})
	writeJSON(w, http.StatusOK, item)
}

// DELETE /api/c2/providers/{id} disables the control plane; it never sends a
// kill to Sliver.
func (s *Server) disableC2Provider(w http.ResponseWriter, r *http.Request) {
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid C2 provider id")
		return
	}
	item, err := s.accessDB().DisableC2Provider(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.disabled",
		Target:    item.Name,
		After:     c2ProviderAuditView(item),
	})
	writeJSON(w, http.StatusOK, item)
}

// POST /api/c2/providers/{id}/enable
func (s *Server) enableC2Provider(w http.ResponseWriter, r *http.Request) {
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid C2 provider id")
		return
	}
	item, err := s.accessDB().EnableC2Provider(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrC2ProviderEnabled) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeAccessError(w, err)
		return
	}
	companyID := item.CompanyID
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.enabled",
		Target:    item.Name,
		After:     c2ProviderAuditView(item),
	})
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) c2ProviderForAdapter(w http.ResponseWriter, r *http.Request) (*db.C2Provider, db.AccessPlaneConfig, bool) {
	id, ok := accessPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid C2 provider id")
		return nil, db.AccessPlaneConfig{}, false
	}
	cfg, ok := s.loadAccessConfig(w)
	if !ok {
		return nil, cfg, false
	}
	provider, err := s.accessDB().GetC2Provider(r.Context(), id)
	if err != nil {
		writeAccessError(w, err)
		return nil, cfg, false
	}
	if provider.Status == "disabled" {
		writeErr(w, http.StatusConflict, "C2 provider is disabled; enable it first")
		return nil, cfg, false
	}
	// Test is a read-only health check: it stays available while C2 is off so
	// an admin can verify a server before enabling the plane. Sync imports
	// sessions and must wait for c2.enabled=true.
	return provider, cfg, true
}

// POST /api/c2/providers/{id}/test
func (s *Server) testC2Provider(w http.ResponseWriter, r *http.Request) {
	provider, _, ok := s.c2ProviderForAdapter(w, r)
	if !ok {
		return
	}
	svc, _, err := s.accessPlane()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	health, err := svc.TestC2Provider(r.Context(), provider.ID)
	companyID := provider.CompanyID
	if err != nil {
		s.recordAccessAudit(r, db.AccessAuditEvent{
			CompanyID: &companyID,
			Action:    "c2.provider.test",
			Target:    provider.Name,
			After:     map[string]any{"result": "failed", "error": err.Error()},
		})
		if errors.Is(err, postex.ErrC2NotConfigured) {
			writeJSON(w, http.StatusNotImplemented, map[string]any{
				"error": "Sliver adapter is not configured",
				"code":  "sliver_adapter_not_configured",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "C2 provider test failed",
			"code":   "c2_provider_unreachable",
			"detail": err.Error(),
		})
		return
	}
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.test",
		Target:    provider.Name,
		After:     map[string]any{"result": "healthy", "version": health.Version},
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "healthy",
		"version":    health.Version,
		"latency_ms": health.LatencyMS,
	})
}

// POST /api/c2/providers/{id}/sync
func (s *Server) syncC2Provider(w http.ResponseWriter, r *http.Request) {
	provider, cfg, ok := s.c2ProviderForAdapter(w, r)
	if !ok {
		return
	}
	if !cfg.C2Enabled {
		writeErr(w, http.StatusConflict, "C2 is disabled")
		return
	}
	svc, disp, err := s.accessPlane()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	summary, err := svc.SyncC2Provider(r.Context(), provider.ID)
	companyID := provider.CompanyID
	if err != nil {
		s.recordAccessAudit(r, db.AccessAuditEvent{
			CompanyID: &companyID,
			Action:    "c2.provider.sync",
			Target:    provider.Name,
			After:     map[string]any{"result": "failed", "error": err.Error()},
		})
		if errors.Is(err, postex.ErrC2NotConfigured) {
			writeJSON(w, http.StatusNotImplemented, map[string]any{
				"error": "Sliver adapter is not configured",
				"code":  "sliver_adapter_not_configured",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "C2 provider sync failed",
			"code":   "c2_provider_sync_failed",
			"detail": err.Error(),
		})
		return
	}
	if disp != nil {
		disp.Notify()
	}
	s.recordAccessAudit(r, db.AccessAuditEvent{
		CompanyID: &companyID,
		Action:    "c2.provider.sync",
		Target:    provider.Name,
		After:     map[string]any{"result": "ok", "summary": summary},
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "summary": summary})
}

// GET /api/c2/listeners returns the read-only Sliver job/listener mirror.
// Listener lifecycle stays in Sliver; the panel never starts or stops them.
func (s *Server) listC2Listeners(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.loadAccessConfig(w)
	if !ok {
		return
	}
	if !s.accessReadable(w, r, cfg) {
		return
	}
	company := accessQueryInt64(r, "company")
	if company == 0 {
		company = accessQueryInt64(r, "company_id")
	}
	items, err := s.accessDB().ListC2Listeners(r.Context(), db.C2ListenerFilter{
		CompanyID:  company,
		ProviderID: accessQueryInt64(r, "provider"),
		Status:     strings.TrimSpace(r.URL.Query().Get("status")),
		Limit:      accessQueryInt(r, "limit", 100),
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"listeners": items, "count": len(items)})
}
