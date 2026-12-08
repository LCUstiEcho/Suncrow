package server

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/geoip"
)

const (
	settingGeoIPSource     = "geoip_source"
	settingGeoIPAutoUpdate = "geoip_auto_update"
	settingGeoIPMaxMindKey = "geoip_maxmind_license_key"
	settingGeoIPLastCheck  = "geoip_last_check"
	settingGeoIPLastError  = "geoip_last_error"
	geoIPCheckInterval     = 6 * time.Hour
	geoIPMaxAge            = 7 * 24 * time.Hour
	geoIPInitialDelay      = 2 * time.Minute
	geoIPRefreshTimeout    = 2 * time.Minute
)

// GeoIPStatus is the settings/API payload. It deliberately keeps the license
// key out and exposes only whether one is stored.
type GeoIPStatus struct {
	geoip.Status
	Source            string `json:"source"`
	AutoUpdate        bool   `json:"auto_update"`
	LicenseKeySet     bool   `json:"license_key_set"`
	LastCheckedAt     string `json:"last_checked_at,omitempty"`
	LastError         string `json:"last_error,omitempty"`
	UpdateRunning     bool   `json:"update_running"`
	AssetsTotal       int64  `json:"assets_total"`
	AssetsWithIP      int64  `json:"assets_with_ip"`
	AssetsWithCountry int64  `json:"assets_with_country"`
}

func (m *Manager) geoIPSource() string {
	source := geoip.SourceDBIP
	if v, ok, err := m.pg.GetSetting(settingGeoIPSource); err == nil && ok {
		if normalized, normErr := geoip.NormalizeSource(v); normErr == nil {
			source = normalized
		}
	}
	return source
}

func (m *Manager) geoIPLicense() string {
	v, _, _ := m.pg.GetSetting(settingGeoIPMaxMindKey)
	return strings.TrimSpace(v)
}

// GeoIPStatus returns the current database, update state and asset coverage.
func (m *Manager) GeoIPStatus(ctx context.Context) GeoIPStatus {
	source := m.geoIPSource()
	path := ""
	if m.geoip != nil {
		path = m.geoip.Path()
	}
	if path == "" {
		path = geoip.DetectPath(m.dir)
	}
	st := GeoIPStatus{
		Status:        geoip.StatusForPath(m.dir, path),
		Source:        source,
		AutoUpdate:    m.pg.GetBool(settingGeoIPAutoUpdate, true),
		LicenseKeySet: m.geoIPLicense() != "",
		UpdateRunning: m.geoipUpdating.Load(),
	}
	if v, _, _ := m.pg.GetSetting(settingGeoIPLastCheck); v != "" {
		st.LastCheckedAt = v
	}
	// The standalone updater writes the manifest but cannot update the settings
	// table, so prefer the newer of the two timestamps for the "Checked" label.
	if manifest, ok := geoip.ReadManifest(m.dir); ok && !manifest.CheckedAt.IsZero() {
		if checked := manifest.CheckedAt.UTC().Format(time.RFC3339); checked > st.LastCheckedAt {
			st.LastCheckedAt = checked
		}
	}
	if v, _, _ := m.pg.GetSetting(settingGeoIPLastError); v != "" {
		st.LastError = v
	}
	if total, withIP, withCountry, err := m.pg.Assets().CountryCoverage(ctx); err == nil {
		st.AssetsTotal, st.AssetsWithIP, st.AssetsWithCountry = total, withIP, withCountry
	}
	return st
}

// ReloadGeoIP reopens the installed database and refreshes stored country
// codes. It is safe to call while lookups are running.
func (m *Manager) ReloadGeoIP(ctx context.Context) (int64, error) {
	m.geoipMu.Lock()
	defer m.geoipMu.Unlock()
	if err := m.reloadGeoIPLocked(); err != nil {
		return 0, err
	}
	refreshCtx, cancel := context.WithTimeout(ctx, geoIPRefreshTimeout)
	defer cancel()
	updated, err := m.pg.Assets().RefreshCountryCodes(refreshCtx)
	if err != nil {
		return updated, err
	}
	log.Printf("[geoip] reloaded %s, refreshed %d assets", m.geoip.Path(), updated)
	return updated, nil
}

func (m *Manager) reloadGeoIPLocked() error {
	path := geoip.DetectPath(m.dir)
	if path == "" {
		return errors.New("no GeoIP database is installed")
	}
	if m.geoip == nil {
		resolver, err := geoip.OpenPath(path)
		if err != nil {
			return err
		}
		m.geoip = resolver
		m.pg.SetCountryResolver(resolver)
		return nil
	}
	return m.geoip.ReloadPath(path)
}

// UpdateGeoIP downloads an updated database and swaps it into the running
// process. A failed download leaves the previous file and resolver untouched.
func (m *Manager) UpdateGeoIP(ctx context.Context, source, licenseKey string) (*geoip.UpdateResult, error) {
	if strings.TrimSpace(os.Getenv("SUNCROW_GEOIP_DB")) != "" {
		return nil, errors.New("SUNCROW_GEOIP_DB overrides the managed database; update that file and reload instead")
	}
	normalized, err := geoip.NormalizeSource(source)
	if err != nil {
		return nil, err
	}
	if normalized == geoip.SourceMaxMind {
		if strings.TrimSpace(licenseKey) == "" {
			licenseKey = m.geoIPLicense()
		}
		if strings.TrimSpace(licenseKey) == "" {
			return nil, errors.New("MaxMind requires a license key")
		}
	}

	m.geoipMu.Lock()
	defer m.geoipMu.Unlock()
	m.geoipUpdating.Store(true)
	defer m.geoipUpdating.Store(false)
	result, err := geoip.Update(ctx, geoip.UpdateOptions{
		DataDir:        m.dir,
		Source:         normalized,
		MaxMindLicense: licenseKey,
	})
	now := time.Now().UTC().Format(time.RFC3339)
	_ = m.pg.SetSetting(settingGeoIPLastCheck, now)
	if err != nil {
		_ = m.pg.SetSetting(settingGeoIPLastError, err.Error())
		return nil, err
	}
	_ = m.pg.SetSetting(settingGeoIPLastError, "")
	if result.Updated || m.geoip == nil {
		if reloadErr := m.reloadGeoIPLocked(); reloadErr != nil {
			_ = m.pg.SetSetting(settingGeoIPLastError, reloadErr.Error())
			return result, reloadErr
		}
		refreshCtx, cancel := context.WithTimeout(ctx, geoIPRefreshTimeout)
		defer cancel()
		if _, refreshErr := m.pg.Assets().RefreshCountryCodes(refreshCtx); refreshErr != nil {
			log.Printf("[geoip] refresh after update: %v", refreshErr)
		}
	}
	return result, nil
}

func (m *Manager) startGeoIPAutoUpdate() {
	if m.geoipCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.geoipCancel = cancel
	go func() {
		timer := time.NewTimer(geoIPInitialDelay)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if m.pg.GetBool(settingGeoIPAutoUpdate, true) {
				source := m.geoIPSource()
				if m.geoip != nil && m.geoip.ChangedSinceOpen(m.geoip.Path()) {
					if _, err := m.ReloadGeoIP(ctx); err != nil && ctx.Err() == nil {
						log.Printf("[geoip] reload changed file: %v", err)
					}
				}
				if geoip.NeedsUpdate(m.dir, source, geoIPMaxAge) {
					if _, err := m.UpdateGeoIP(ctx, source, ""); err != nil && ctx.Err() == nil {
						log.Printf("[geoip] automatic update: %v", err)
					}
				}
			}
			timer.Reset(geoIPCheckInterval)
		}
	}()
}
