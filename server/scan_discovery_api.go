package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"gopkg.in/yaml.v3"
)

const scanDiscoveryConfigMaxBody = 128 << 10

// GET /api/scan/discovery-providers
// The response is masked: provider names and credential counts only.
func (s *Server) getScanDiscoveryProviders(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	cfg, err := store.GetScanDiscoveryConfig(db.ScanDiscoverySubfinder)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, scanDiscoveryResponse(cfg))
}

// PUT /api/scan/discovery-providers
// Body: {"enabled":bool,"yaml":"provider: [key]","clear":bool}. An empty yaml
// keeps the existing credentials, so the enabled switch never needs a secret.
func (s *Server) updateScanDiscoveryProviders(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, scanDiscoveryConfigMaxBody)
	var in struct {
		Enabled *bool  `json:"enabled"`
		YAML    string `json:"yaml"`
		Clear   bool   `json:"clear"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	current, err := store.GetScanDiscoveryConfig(db.ScanDiscoverySubfinder)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	enabled := current.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	providers := current.Providers
	switch {
	case in.Clear:
		providers = map[string][]string{}
	case strings.TrimSpace(in.YAML) != "":
		parsed, err := parseScanDiscoveryYAML(in.YAML)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		providers = parsed
	}
	cfg, err := store.SaveScanDiscoveryConfig(db.ScanDiscoverySubfinder, enabled, providers, s.approver(r))
	if errors.Is(err, db.ErrScanDiscoveryInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, scanDiscoveryResponse(cfg))
}

func scanDiscoveryResponse(cfg *db.ScanDiscoveryConfig) map[string]any {
	return map[string]any{
		"name":       cfg.Name,
		"enabled":    cfg.Enabled,
		"configured": cfg.Configured(),
		"providers":  cfg.ProviderList(),
		"updated_by": cfg.UpdatedBy,
		"updated_at": cfg.UpdatedAt,
	}
}

// parseScanDiscoveryYAML accepts subfinder's provider-config shape. Both
// "provider: key" and "provider: [key, key2]" are accepted; nested structures
// are rejected because they would be a different format, not a credential.
func parseScanDiscoveryYAML(text string) (map[string][]string, error) {
	if len(text) > scanDiscoveryConfigMaxBody {
		return nil, errors.New("provider configuration is too large")
	}
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(text), &raw); err != nil {
		return nil, errors.New("invalid provider YAML: " + err.Error())
	}
	out := make(map[string][]string, len(raw))
	for name, value := range raw {
		switch v := value.(type) {
		case nil:
			out[name] = nil
		case string:
			out[name] = []string{v}
		case []any:
			values := make([]string, 0, len(v))
			for _, item := range v {
				s, ok := item.(string)
				if !ok {
					return nil, errors.New("provider " + name + " must contain strings")
				}
				values = append(values, s)
			}
			out[name] = values
		default:
			return nil, errors.New("provider " + name + " must be a string or a list of strings")
		}
	}
	return db.NormalizeScanDiscoveryProviders(out)
}

// GET /api/scan-node/v1/discovery-providers
// The node keeps this file in memory/temp storage only; credentials are never
// written into work-item params or result artifacts.
func (s *Server) scanNodeDiscoveryProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.scanNodeFromRequest(w, r); !ok {
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	providers, err := store.EnabledScanDiscoveryProviders(db.ScanDiscoverySubfinder)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(providers) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	raw, err := yaml.Marshal(providers)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, strings.NewReader(string(raw)))
}
