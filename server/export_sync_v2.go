package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func writeExportResult(w http.ResponseWriter, data []byte, filename, contentType string, meta exportBuildMeta) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if meta.FieldSchema != "" {
		w.Header().Set("X-Suncrow-Field-Schema", meta.FieldSchema)
	}
	if meta.Truncated {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// GET /api/assets/export
func (s *Server) exportAssets(w http.ResponseWriter, r *http.Request) {
	if s.assetStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	aq, err := parseAssetListQuery(q)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" && format != "xlsx" {
		writeErr(w, http.StatusBadRequest, "format must be csv, json or xlsx")
		return
	}
	if format == "xlsx" && aq.typ == "" {
		if aq.companyID <= 0 {
			writeErr(w, http.StatusBadRequest, "company_id or type is required for xlsx export")
			return
		}
		if _, err := selectedAssetXLSXSheets(q.Get("types")); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	data, filename, contentType, meta, err := s.buildAssetsExport(r.Context(), aq, format, q.Get("types"), nil)
	if err != nil {
		writeExportBuildError(w, err)
		return
	}
	writeExportResult(w, data, filename, contentType, meta)
}

// GET /api/asset-planes/{plane}/items/export
func (s *Server) exportAssetPlaneItems(w http.ResponseWriter, r *http.Request) {
	if s.assetPlaneStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	q := r.URL.Query()
	scope, status, err := s.resolveExportOwnerScope(q, s.requestPrincipal(r))
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	filter, format, err := parseAssetPlaneExportParams(q, plane, scope)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	data, filename, contentType, meta, err := s.buildAssetPlaneExport(r.Context(), s.assetPlaneStore(), filter, format, nil)
	if err != nil {
		writeExportBuildError(w, err)
		return
	}
	writeExportResult(w, data, filename, contentType, meta)
}

// GET /api/companies/{id}/assets/export
func (s *Server) exportCompanyAssets(w http.ResponseWriter, r *http.Request) {
	if s.assetStore() == nil || s.assetPlaneStore() == nil || s.companyStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "xlsx"
	}
	if format != "xlsx" && format != "csv" && format != "json" {
		writeErr(w, http.StatusBadRequest, "invalid_format")
		return
	}
	company, err := s.companyStore().GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	data, filename, contentType, meta, err := s.buildCompanyAssetsExport(r.Context(), id, format, nil)
	if err != nil {
		writeExportBuildError(w, err)
		return
	}
	writeExportResult(w, data, filename, contentType, meta)
}

func writeExportBuildError(w http.ResponseWriter, err error) {
	message := err.Error()
	if strings.Contains(message, "invalid_type") ||
		strings.Contains(message, "invalid_filter") ||
		strings.Contains(message, "invalid_tag") ||
		strings.Contains(message, "invalid_archived") ||
		strings.Contains(message, "format") {
		writeErr(w, http.StatusBadRequest, message)
		return
	}
	if strings.Contains(message, "company not found") {
		writeErr(w, http.StatusNotFound, message)
		return
	}
	writeErr(w, http.StatusInternalServerError, message)
}
