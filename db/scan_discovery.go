package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ScanDiscoverySubfinder is the only discovery backend configured here today.
// The table is keyed by name so another engine can reuse the same shape without
// a schema change.
const ScanDiscoverySubfinder = "subfinder"

const (
	scanDiscoveryMaxProviders     = 64
	scanDiscoveryMaxValuesPerKey  = 8
	scanDiscoveryMaxValueBytes    = 1024
	scanDiscoveryMaxConfigBytes   = 64 << 10
	scanDiscoveryMaxProviderBytes = 64
)

var ErrScanDiscoveryInvalid = errors.New("invalid scan discovery configuration")

// subfinderProviderNames mirrors subfinder's provider-config keys. Keeping the
// allowlist here means a typo is rejected instead of silently ignored by the
// engine, and no arbitrary YAML structure can be smuggled into the node file.
var subfinderProviderNames = map[string]bool{
	"bevigil": true, "binaryedge": true, "bufferover": true, "builtwith": true,
	"c99": true, "censys": true, "certspotter": true, "chaos": true,
	"chinaz": true, "dnsdb": true, "dnsrepo": true, "facebook": true,
	"fofa": true, "fullhunt": true, "github": true, "hunter": true,
	"intelx": true, "leakix": true, "netlas": true, "passivetotal": true,
	"quake": true, "redhuntlabs": true, "robtex": true, "securitytrails": true,
	"shodan": true, "threatbook": true, "virustotal": true, "whoisxmlapi": true,
	"zoomeyeapi": true,
}

// ScanDiscoveryConfig is the decrypted discovery configuration. Providers maps
// a provider name to its credential values; the panel only ever sees the names
// and value counts.
type ScanDiscoveryConfig struct {
	Name      string
	Enabled   bool
	Providers map[string][]string
	UpdatedBy string
	UpdatedAt time.Time
}

func (c ScanDiscoveryConfig) Configured() bool { return len(c.Providers) > 0 }

// ProviderStatus is the write-only view returned to the panel.
type ScanDiscoveryProviderStatus struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// NormalizeScanDiscoveryProviders validates and canonicalizes a provider map.
// It is exported so the HTTP layer can reject bad input before touching the DB.
func NormalizeScanDiscoveryProviders(in map[string][]string) (map[string][]string, error) {
	out := make(map[string][]string, len(in))
	for rawName, rawValues := range in {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if name == "" || len(name) > scanDiscoveryMaxProviderBytes || !subfinderProviderNames[name] {
			return nil, fmt.Errorf("%w: unsupported subfinder provider %q", ErrScanDiscoveryInvalid, rawName)
		}
		if len(rawValues) > scanDiscoveryMaxValuesPerKey {
			return nil, fmt.Errorf("%w: provider %q has more than %d values", ErrScanDiscoveryInvalid, name, scanDiscoveryMaxValuesPerKey)
		}
		values := make([]string, 0, len(rawValues))
		for _, raw := range rawValues {
			value := strings.TrimSpace(raw)
			if value == "" {
				continue
			}
			if len(value) > scanDiscoveryMaxValueBytes {
				return nil, fmt.Errorf("%w: provider %q value exceeds %d bytes", ErrScanDiscoveryInvalid, name, scanDiscoveryMaxValueBytes)
			}
			if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				return nil, fmt.Errorf("%w: provider %q value contains control characters", ErrScanDiscoveryInvalid, name)
			}
			values = append(values, value)
		}
		if len(values) > 0 {
			out[name] = values
		}
	}
	if len(out) > scanDiscoveryMaxProviders {
		return nil, fmt.Errorf("%w: more than %d providers", ErrScanDiscoveryInvalid, scanDiscoveryMaxProviders)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	if len(raw) > scanDiscoveryMaxConfigBytes {
		return nil, fmt.Errorf("%w: configuration exceeds %d bytes", ErrScanDiscoveryInvalid, scanDiscoveryMaxConfigBytes)
	}
	return out, nil
}

func openScanDiscoveryProviders(raw string) (map[string][]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" || raw == "null" {
		return map[string][]string{}, nil
	}
	plain, err := openSecret(colScanDiscoveryConfig, raw)
	if err != nil {
		return nil, err
	}
	var providers map[string][]string
	if err := json.Unmarshal([]byte(plain), &providers); err != nil {
		return nil, fmt.Errorf("parse scan discovery config: %w", err)
	}
	if providers == nil {
		providers = map[string][]string{}
	}
	return providers, nil
}

// GetScanDiscoveryConfig loads and decrypts one discovery configuration.
func (s *ScanStore) GetScanDiscoveryConfig(name string) (*ScanDiscoveryConfig, error) {
	out := &ScanDiscoveryConfig{Name: name, Providers: map[string][]string{}}
	var raw string
	err := s.db.QueryRow(`
SELECT enabled, config::text, updated_by, updated_at
FROM scan_discovery_configs WHERE name=$1`, name).
		Scan(&out.Enabled, &raw, &out.UpdatedBy, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	providers, err := openScanDiscoveryProviders(raw)
	if err != nil {
		return nil, err
	}
	out.Providers = providers
	return out, nil
}

// SaveScanDiscoveryConfig replaces the provider set. Values are sealed before
// they touch the database; an empty map deliberately clears all providers.
func (s *ScanStore) SaveScanDiscoveryConfig(name string, enabled bool, providers map[string][]string, updatedBy string) (*ScanDiscoveryConfig, error) {
	clean, err := NormalizeScanDiscoveryProviders(providers)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, err
	}
	sealed, err := sealSecret(colScanDiscoveryConfig, string(raw))
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`
INSERT INTO scan_discovery_configs(name, enabled, config, updated_by, updated_at)
VALUES ($1,$2,$3::jsonb,$4,now())
ON CONFLICT (name) DO UPDATE SET
    enabled=$2, config=$3::jsonb, updated_by=$4, updated_at=now()`,
		name, enabled, sealed, strings.TrimSpace(updatedBy))
	if err != nil {
		return nil, err
	}
	return s.GetScanDiscoveryConfig(name)
}

// EnabledScanDiscoveryProviders returns the decrypted providers only when the
// configuration is enabled and non-empty.
func (s *ScanStore) EnabledScanDiscoveryProviders(name string) (map[string][]string, error) {
	cfg, err := s.GetScanDiscoveryConfig(name)
	if err != nil || cfg == nil || !cfg.Enabled || !cfg.Configured() {
		return map[string][]string{}, err
	}
	return cfg.Providers, nil
}

// ScanDiscoveryProviderList is the masked, sorted status view.
func (c ScanDiscoveryConfig) ProviderList() []ScanDiscoveryProviderStatus {
	out := make([]ScanDiscoveryProviderStatus, 0, len(c.Providers))
	for name, values := range c.Providers {
		out = append(out, ScanDiscoveryProviderStatus{Name: name, Count: len(values)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
