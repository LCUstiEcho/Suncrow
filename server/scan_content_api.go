package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

// GET /api/scan/content?kind=
func (s *Server) listScanContent(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && kind != "wordlist" && kind != "nuclei_template" {
		writeErr(w, http.StatusBadRequest, "kind must be wordlist or nuclei_template")
		return
	}
	items, err := store.ListScanContent(kind)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": items, "count": len(items)})
}

// POST /api/scan/content (multipart: kind, name, file)
func (s *Server) uploadScanContent(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(scan.MaxScanContentBytes)+(1<<20))
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	kind := strings.TrimSpace(r.FormValue("kind"))
	name := strings.TrimSpace(r.FormValue("name"))
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(scan.MaxScanContentBytes)+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body) > scan.MaxScanContentBytes {
		writeErr(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("file exceeds the %d byte limit", scan.MaxScanContentBytes))
		return
	}
	filename := filepath.Base(strings.TrimSpace(header.Filename))
	if name == "" {
		name = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	if err := validateScanContent(kind, filename, body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sum := sha256.Sum256(body)
	item, err := store.CreateScanContent(kind, name, filename, hex.EncodeToString(sum[:]), body, s.approver(r))
	if errors.Is(err, db.ErrScanContentExists) {
		writeErr(w, http.StatusConflict, "a content item with this kind and name already exists")
		return
	}
	if errors.Is(err, db.ErrScanContentInUse) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, db.ErrScanContentInvalid) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"content": item})
}

// DELETE /api/scan/content/{id}
func (s *Server) deleteScanContent(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid content id")
		return
	}
	if err := store.DeleteScanContent(id); errors.Is(err, db.ErrScanContentNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	} else if errors.Is(err, db.ErrScanContentInUse) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// GET /api/scan-node/v1/content/{id}
func (s *Server) scanNodeContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.scanNodeFromRequest(w, r); !ok {
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "scan plane is not configured")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid content id")
		return
	}
	item, body, err := store.GetScanContent(id)
	if errors.Is(err, db.ErrScanContentNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	contentType := "text/plain; charset=utf-8"
	if item.Kind == "nuclei_template" {
		contentType = "application/yaml; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Content-SHA256", item.SHA256)
	w.Header().Set("X-Content-Kind", item.Kind)
	if disposition := mime.FormatMediaType("attachment", map[string]string{"filename": item.Filename}); disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	if _, err := w.Write(body); err != nil {
		return
	}
}

func validateScanContent(kind, filename string, body []byte) error {
	if kind != "wordlist" && kind != "nuclei_template" {
		return errors.New("kind must be wordlist or nuclei_template")
	}
	if len(body) == 0 {
		return errors.New("file is empty")
	}
	if !utf8.Valid(body) {
		return errors.New("file must be valid UTF-8 text")
	}
	if strings.IndexByte(string(body), 0) >= 0 {
		return errors.New("file must not contain NUL bytes")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch kind {
	case "wordlist":
		if ext != ".txt" && ext != ".lst" && ext != ".wordlist" {
			return errors.New("wordlist filename must end in .txt, .lst or .wordlist")
		}
		lines := 0
		for _, line := range strings.Split(string(body), "\n") {
			if strings.TrimSpace(line) != "" {
				lines++
			}
		}
		if lines == 0 {
			return errors.New("wordlist has no entries")
		}
	case "nuclei_template":
		if ext != ".yaml" && ext != ".yml" {
			return errors.New("nuclei template filename must end in .yaml or .yml")
		}
		text := string(body)
		if !strings.Contains(text, "id:") || !strings.Contains(text, "info:") {
			return errors.New("nuclei template must contain id: and info: blocks")
		}
	}
	return nil
}
