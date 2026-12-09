package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const maxCompanyLogoRequestBytes = db.MaxCompanyLogoBytes + (1 << 20)

var allowedCompanyLogoTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
}

func companyIDFromRequest(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid company id")
		return 0, false
	}
	return id, true
}

// GET /api/companies/{id}/logo
func (s *Server) companyLogo(w http.ResponseWriter, r *http.Request) {
	cs := s.companyStore()
	if cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := companyIDFromRequest(w, r)
	if !ok {
		return
	}
	company, err := cs.GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	if err := cs.EnrichCompanyLogo(company); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	blob, err := cs.GetCompanyLogoBlob(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if blob != nil {
		w.Header().Set("Content-Type", blob.ContentType)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(blob.Data)
		return
	}
	target := company.AutoLogoURL
	if company.Logo != nil {
		target = strings.TrimSpace(*company.Logo)
	}
	if target == "" {
		writeErr(w, http.StatusNotFound, "logo unavailable")
		return
	}
	contentType, body, err := s.fetchRemoteFavicon(r.Context(), target)
	if err != nil {
		writeErr(w, http.StatusNotFound, "logo unavailable")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(body)
}

// PUT /api/companies/{id}/logo
func (s *Server) setCompanyLogo(w http.ResponseWriter, r *http.Request) {
	cs := s.companyStore()
	if cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := companyIDFromRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		URL   string `json:"url"`
		Reset bool   `json:"reset"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Reset {
		if err := cs.ResetCompanyLogo(id); err != nil {
			if errors.Is(err, db.ErrCompanyNotFound) {
				writeErr(w, http.StatusNotFound, "company not found")
			} else {
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"logo_source": "auto"})
		return
	}
	raw := strings.TrimSpace(req.URL)
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || len(raw) > 2048 {
		writeErr(w, http.StatusBadRequest, "logo URL must be an http(s) URL")
		return
	}
	if err := cs.SetCompanyLogoURL(id, parsed.String()); err != nil {
		if errors.Is(err, db.ErrCompanyNotFound) {
			writeErr(w, http.StatusNotFound, "company not found")
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logo_source": "custom"})
}

// POST /api/companies/{id}/logo (multipart field "file")
func (s *Server) uploadCompanyLogo(w http.ResponseWriter, r *http.Request) {
	cs := s.companyStore()
	if cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := companyIDFromRequest(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCompanyLogoRequestBytes)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart body")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll() //nolint:errcheck
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, db.MaxCompanyLogoBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "cannot read file")
		return
	}
	if len(data) == 0 || len(data) > db.MaxCompanyLogoBytes {
		writeErr(w, http.StatusBadRequest, "logo file must be at most 512 KB")
		return
	}
	contentType := http.DetectContentType(data)
	if !allowedCompanyLogoTypes[contentType] {
		writeErr(w, http.StatusBadRequest, "logo must be PNG, JPEG or WebP")
		return
	}
	if err := cs.SetCompanyLogoBlob(id, contentType, data); err != nil {
		if errors.Is(err, db.ErrCompanyNotFound) {
			writeErr(w, http.StatusNotFound, "company not found")
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logo_source": "custom"})
}
