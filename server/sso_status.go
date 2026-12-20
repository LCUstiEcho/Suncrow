package server

import (
	"context"
	"net/http"
	"sort"
	"time"
)

type microsoftSSOStatusResponse struct {
	Configured     bool      `json:"configured"`
	ProviderID     string    `json:"provider_id,omitempty"`
	TenantID       string    `json:"tenant_id,omitempty"`
	ClientID       string    `json:"client_id,omitempty"`
	RedirectURL    string    `json:"redirect_url,omitempty"`
	AllowedTenants []string  `json:"allowed_tenants,omitempty"`
	DiscoveryOK    bool      `json:"discovery_ok"`
	SigningKeysOK  bool      `json:"signing_keys_ok"`
	Error          string    `json:"error,omitempty"`
	CheckedAt      time.Time `json:"checked_at"`
}

// GET /api/admin/sso/microsoft/status — admin-only diagnostics for the
// Microsoft Entra ID SSO configuration. It never returns the client secret and
// performs a live discovery + JWKS probe with a 10 second budget.
func (s *Server) adminMicrosoftSSOStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	out := microsoftSSOStatusResponse{CheckedAt: time.Now().UTC()}
	o := s.microsoftOIDC
	if o == nil {
		out.Error = s.microsoftOIDCErr
		if out.Error == "" {
			out.Error = "Microsoft SSO is not configured"
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Configured = true
	out.ProviderID = o.providerID()
	out.TenantID = o.cfg.TenantID
	out.ClientID = o.cfg.ClientID
	out.RedirectURL = o.cfg.RedirectURL
	for tenant := range o.cfg.AllowedTenants {
		out.AllowedTenants = append(out.AllowedTenants, tenant)
	}
	sort.Strings(out.AllowedTenants)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	discoveryOK, keysOK, err := o.probe(ctx)
	out.DiscoveryOK = discoveryOK
	out.SigningKeysOK = keysOK
	if err != nil {
		out.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}
