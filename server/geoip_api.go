package server

import (
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/geoip"
)

// getGeoIPStatus is the settings card's read path.
func (s *Server) getGeoIPStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.m.GeoIPStatus(r.Context()))
}

// putGeoIPSettings stores auto-update/source/license without downloading.
func (s *Server) putGeoIPSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AutoUpdate *bool   `json:"auto_update"`
		Source     *string `json:"source"`
		LicenseKey *string `json:"license_key"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Source != nil {
		source, err := geoip.NormalizeSource(*req.Source)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.m.pg.SetSetting(settingGeoIPSource, source); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.AutoUpdate != nil {
		if err := s.m.pg.SetBool(settingGeoIPAutoUpdate, *req.AutoUpdate); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.LicenseKey != nil {
		if err := s.m.pg.SetSetting(settingGeoIPMaxMindKey, strings.TrimSpace(*req.LicenseKey)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.m.GeoIPStatus(r.Context()))
}

// updateGeoIPNow downloads and atomically installs a database. A source and
// license key in the body are persisted before the download so a retry from
// the UI keeps the same provider.
func (s *Server) updateGeoIPNow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source     string `json:"source"`
		LicenseKey string `json:"license_key"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	source, err := geoip.NormalizeSource(req.Source)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Source == "" {
		source = s.m.geoIPSource()
	}
	if err := s.m.pg.SetSetting(settingGeoIPSource, source); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.LicenseKey != "" {
		if err := s.m.pg.SetSetting(settingGeoIPMaxMindKey, req.LicenseKey); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	result, err := s.m.UpdateGeoIP(r.Context(), source, req.LicenseKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  err.Error(),
			"status": s.m.GeoIPStatus(r.Context()),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": result,
		"status": s.m.GeoIPStatus(r.Context()),
	})
}

// reloadGeoIP swaps a manually replaced file into the running process and
// refreshes stored country codes.
func (s *Server) reloadGeoIP(w http.ResponseWriter, r *http.Request) {
	updated, err := s.m.ReloadGeoIP(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"refreshed": updated,
		"status":    s.m.GeoIPStatus(r.Context()),
	})
}
