package server

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) companyAssetSnapshotStore(w http.ResponseWriter) (*db.AssetStore, *db.CompanyStore, bool) {
	as := s.assetStore()
	cs := s.companyStore()
	if as == nil || cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return nil, nil, false
	}
	return as, cs, true
}

func (s *Server) companyExists(w http.ResponseWriter, cs *db.CompanyStore, id int64) bool {
	company, err := cs.GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return false
	}
	return true
}

// POST /api/companies/{id}/asset-snapshots
func (s *Server) createCompanyAssetSnapshot(w http.ResponseWriter, r *http.Request) {
	as, cs, ok := s.companyAssetSnapshotStore(w)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := decode(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := db.ValidateCompanyAssetSnapshotNote(req.Note); err != nil {
		writeErr(w, http.StatusBadRequest, "snapshot_note_too_long")
		return
	}
	if !s.companyExists(w, cs, id) {
		return
	}
	snapshot, err := as.CreateCompanyAssetSnapshot(id, s.approver(r), req.Note)
	if errors.Is(err, db.ErrCompanyAssetSnapshotNoteTooLong) {
		writeErr(w, http.StatusBadRequest, "snapshot_note_too_long")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, snapshot)
}

// GET /api/companies/{id}/asset-snapshots
func (s *Server) listCompanyAssetSnapshots(w http.ResponseWriter, r *http.Request) {
	as, cs, ok := s.companyAssetSnapshotStore(w)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, convErr := strconv.Atoi(raw)
		if convErr != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid_limit")
			return
		}
		limit = parsed
	}
	if !s.companyExists(w, cs, id) {
		return
	}
	snapshots, err := as.ListCompanyAssetSnapshots(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"company_id": id,
		"snapshots":  snapshots,
	})
}

// GET /api/companies/{id}/asset-snapshots/{sid}
func (s *Server) getCompanyAssetSnapshot(w http.ResponseWriter, r *http.Request) {
	as, cs, ok := s.companyAssetSnapshotStore(w)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	snapshotID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("sid")), 10, 64)
	if err != nil || snapshotID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid snapshot id")
		return
	}
	if !s.companyExists(w, cs, id) {
		return
	}
	snapshot, err := as.GetCompanyAssetSnapshot(id, snapshotID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if snapshot == nil {
		writeErr(w, http.StatusNotFound, "asset snapshot not found")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

// GET /api/companies/{id}/asset-snapshots/diff?from=<sid>&to=<sid>&limit=200
func (s *Server) diffCompanyAssetSnapshots(w http.ResponseWriter, r *http.Request) {
	as, cs, ok := s.companyAssetSnapshotStore(w)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	fromID, fromErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("from")), 10, 64)
	toID, toErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("to")), 10, 64)
	if fromErr != nil || toErr != nil || fromID <= 0 || toID <= 0 || fromID == toID {
		writeErr(w, http.StatusBadRequest, "from and to must be two different snapshot ids")
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, convErr := strconv.Atoi(raw)
		if convErr != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid_limit")
			return
		}
		limit = parsed
	}
	if !s.companyExists(w, cs, id) {
		return
	}
	diff, err := as.DiffCompanyAssetSnapshots(r.Context(), id, fromID, toID, limit)
	if errors.Is(err, db.ErrCompanyAssetSnapshotNotFound) {
		writeErr(w, http.StatusNotFound, "asset snapshot not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diff)
}
