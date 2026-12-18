package server

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

const maxScanImportBytes = 64 << 20

func (s *Server) scanImportScope(companyID int64) (db.AssetOwnerScope, error) {
	store := s.assetPlaneStore()
	if store == nil {
		return db.AssetOwnerScope{}, errors.New("asset plane store unavailable")
	}
	if companyID > 0 {
		return store.ResolveOwnerScope("", companyID, false)
	}
	return store.ResolveOwnerScope("", 0, true)
}

func (s *Server) scanImportScopeAllowed(r *http.Request, companyID int64) bool {
	scope, err := s.scanImportScope(companyID)
	if err != nil {
		return false
	}
	return authorizeAssetPlaneScope(s.requestPrincipal(r), scope)
}

func writeScanImportError(w http.ResponseWriter, err error, item *db.ScanImport) {
	status := http.StatusInternalServerError
	message := "scan import failed"
	switch {
	case errors.Is(err, db.ErrScanImportValidation):
		status, message = http.StatusBadRequest, "invalid scan import request"
	case errors.Is(err, db.ErrScanImportUnsupportedPlane):
		status, message = http.StatusUnprocessableEntity, "unsupported scan import plane"
	case errors.Is(err, db.ErrScanImportParse):
		status, message = http.StatusUnprocessableEntity, "scanner output could not be parsed"
	case errors.Is(err, db.ErrScanImportProcessing):
		status, message = http.StatusConflict, "scan import is already processing"
	default:
		var ie *assetplane.IngestError
		if errors.As(err, &ie) && ie.Code != "" {
			status = http.StatusUnprocessableEntity
			message = "scan import was rejected by the ingest pipeline"
		}
	}
	payload := map[string]any{"error": message}
	if item != nil {
		payload["import"] = item
	}
	writeJSON(w, status, payload)
}

// POST /api/scan/import
func (s *Server) importScanOutput(w http.ResponseWriter, r *http.Request) {
	principal := s.requestPrincipal(r)
	if principal == nil || !principal.Permissions().Has(perm.Operate) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxScanImportBytes+(8<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart body")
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
		writeErr(w, http.StatusBadRequest, "file could not be read")
		return
	}
	if len(content) > maxScanImportBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "scan import exceeds 64 MiB")
		return
	}
	companyID, err := optionalScanImportFormID(r.FormValue("company_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "company_id must be a positive integer")
		return
	}
	taskID, err := optionalScanImportFormID(r.FormValue("task_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "task_id must be a positive integer")
		return
	}
	networkScopeID, err := optionalScanImportFormID(r.FormValue("network_scope_id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "network_scope_id must be a positive integer")
		return
	}
	assetPlane := strings.ToLower(strings.TrimSpace(r.FormValue("asset_plane")))
	if assetPlane == "" {
		assetPlane = assetplane.PlaneExternal
	}
	if assetPlane != assetplane.PlaneExternal && assetPlane != assetplane.PlaneIntranet {
		writeErr(w, http.StatusUnprocessableEntity, "unsupported scan import plane")
		return
	}
	if assetPlane == assetplane.PlaneExternal && networkScopeID > 0 {
		writeErr(w, http.StatusBadRequest, "network_scope_id is only valid for intranet imports")
		return
	}
	effectiveCompanyID, _, err := store.ResolveImportTarget(companyID, taskID)
	if err != nil {
		if errors.Is(err, db.ErrScanImportValidation) {
			writeErr(w, http.StatusBadRequest, "invalid scan import target")
		} else {
			writeErr(w, http.StatusInternalServerError, "scan import failed")
		}
		return
	}
	if assetPlane == assetplane.PlaneIntranet && effectiveCompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required for intranet imports")
		return
	}
	if !s.scanImportScopeAllowed(r, effectiveCompanyID) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(r.FormValue("idempotency_key"))
	}
	format := strings.TrimSpace(r.FormValue("format"))
	if format == "" {
		format = scanImportFormatFromName(header.Filename)
	}
	item, duplicate, err := store.ImportScanOutput(db.ImportScanOutputReq{
		CompanyID:      companyID,
		TaskID:         taskID,
		Format:         format,
		Filename:       header.Filename,
		ContentType:    header.Header.Get("Content-Type"),
		Content:        content,
		CreatedBy:      s.approver(r),
		AssetPlane:     assetPlane,
		NetworkScopeID: networkScopeID,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeScanImportError(w, err, item)
		return
	}
	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	payload := map[string]any{"import": item, "duplicate": duplicate}
	if item != nil && item.Ingest != nil {
		payload["ingest"] = item.Ingest
	}
	writeJSON(w, status, payload)
}

func optionalScanImportFormID(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("id must be a positive integer")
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

func (s *Server) scanImportVisible(r *http.Request, item *db.ScanImport) bool {
	if item == nil {
		return false
	}
	companyID := int64(0)
	if item.CompanyID != nil {
		companyID = *item.CompanyID
	}
	return s.scanImportScopeAllowed(r, companyID)
}

// GET /api/scan/imports
func (s *Server) listScanImports(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	q := r.URL.Query()
	companyID, err := optionalPositiveInt64(q, "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "company_id must be a positive integer")
		return
	}
	unassignedFlag, ok := parseOwnerScopeQueryParam(q.Get("unassigned"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "unassigned must be 0, 1, true or false")
		return
	}
	if companyID > 0 && unassignedFlag {
		writeErr(w, http.StatusBadRequest, "company_id and unassigned are mutually exclusive")
		return
	}
	unassignedOnly := unassignedFlag
	rawScope := strings.TrimSpace(q.Get("owner_scope"))
	switch {
	case rawScope == "":
	case rawScope == "all":
		if companyID > 0 || unassignedFlag {
			writeErr(w, http.StatusBadRequest, "owner_scope=all conflicts with company_id/unassigned")
			return
		}
	case rawScope == "unassigned":
		if companyID > 0 {
			writeErr(w, http.StatusBadRequest, "owner_scope=unassigned conflicts with company_id")
			return
		}
		unassignedOnly = true
	case strings.HasPrefix(rawScope, "company:"):
		scopeID, parseErr := strconv.ParseInt(strings.TrimPrefix(rawScope, "company:"), 10, 64)
		if parseErr != nil || scopeID <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid owner_scope")
			return
		}
		if unassignedFlag {
			writeErr(w, http.StatusBadRequest, "owner_scope conflicts with unassigned")
			return
		}
		if companyID > 0 && companyID != scopeID {
			writeErr(w, http.StatusBadRequest, "owner_scope conflicts with company_id")
			return
		}
		companyID = scopeID
	default:
		writeErr(w, http.StatusBadRequest, "invalid owner_scope")
		return
	}
	if companyID > 0 {
		scope, err := s.scanImportScope(companyID)
		if err != nil {
			if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
				writeErr(w, http.StatusNotFound, "owner scope not found")
			} else {
				writeErr(w, http.StatusBadRequest, "invalid company_id")
			}
			return
		}
		if !authorizeAssetPlaneScope(s.requestPrincipal(r), scope) {
			writeErr(w, http.StatusForbidden, "Forbidden")
			return
		}
	} else if unassignedOnly && !s.scanImportScopeAllowed(r, 0) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	limit, offset, err := parseIngestPage(q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	items, total, err := store.ListScanImports(companyID, unassignedOnly, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "scan import list failed")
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
		writeErr(w, http.StatusInternalServerError, "scan import lookup failed")
		return
	}
	if !s.scanImportVisible(r, item) {
		writeErr(w, http.StatusNotFound, "scan import not found")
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
	item, err := store.GetScanImport(id)
	if errors.Is(err, db.ErrScanImportNotFound) {
		writeErr(w, http.StatusNotFound, "scan import not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "scan import lookup failed")
		return
	}
	if !s.scanImportVisible(r, item) {
		writeErr(w, http.StatusNotFound, "scan import not found")
		return
	}
	limit, offset, err := parseIngestPage(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	items, total, err := store.ListScanImportItems(id, limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "scan import items lookup failed")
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
