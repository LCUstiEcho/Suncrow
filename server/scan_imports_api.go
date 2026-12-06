package server

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const maxScanImportBytes = 64 << 20

// POST /api/scan/import
func (s *Server) importScanOutput(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxScanImportBytes+(8<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxScanImportBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(content) > maxScanImportBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "scan import exceeds 64 MiB")
		return
	}
	companyID, err := optionalScanImportFormID(r.FormValue("company_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	taskID, err := optionalScanImportFormID(r.FormValue("task_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	format := strings.TrimSpace(r.FormValue("format"))
	if format == "" {
		format = scanImportFormatFromName(header.Filename)
	}
	item, duplicate, err := store.ImportScanOutput(db.ImportScanOutputReq{
		CompanyID:   companyID,
		TaskID:      taskID,
		Format:      format,
		Filename:    header.Filename,
		ContentType: header.Header.Get("Content-Type"),
		Content:     content,
		CreatedBy:   s.approver(r),
	})
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, db.ErrScanImportValidation):
			status = http.StatusBadRequest
		case errors.Is(err, db.ErrScanImportParse):
			status = http.StatusUnprocessableEntity
		}
		payload := map[string]any{"error": err.Error()}
		if item != nil {
			payload["import"] = item
		}
		writeJSON(w, status, payload)
		return
	}
	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"import": item, "duplicate": duplicate})
}

func optionalScanImportFormID(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("company_id and task_id must be positive integers")
	}
	return n, nil
}

func scanImportFormatFromName(name string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".xml":
		return "nmap-xml"
	case ".json":
		return "ffuf-json"
	case ".txt":
		return "subfinder-plain"
	default:
		return ""
	}
}

// GET /api/scan/imports
func (s *Server) listScanImports(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	companyID, err := optionalPositiveInt64(r.URL.Query(), "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := store.ListScanImports(companyID, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imports": items, "count": len(items), "total": total})
}

// GET /api/scan/imports/{id}
func (s *Server) getScanImport(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanImportID(w, r)
	if !ok {
		return
	}
	item, err := store.GetScanImport(id)
	if errors.Is(err, db.ErrScanImportNotFound) {
		writeErr(w, http.StatusNotFound, "scan import not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"import": item})
}

// GET /api/scan/imports/{id}/items
func (s *Server) listScanImportItems(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, ok := scanImportID(w, r)
	if !ok {
		return
	}
	if _, err := store.GetScanImport(id); errors.Is(err, db.ErrScanImportNotFound) {
		writeErr(w, http.StatusNotFound, "scan import not found")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := store.ListScanImportItems(id, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "total": total})
}

func scanImportID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid scan import id")
		return 0, false
	}
	return id, true
}
