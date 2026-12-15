package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
)

func (s *Server) intranetImportTarget(w http.ResponseWriter, r *http.Request) (db.AssetOwnerScope, int64, bool) {
	if r.PathValue("plane") != db.AssetPlaneIntranet {
		writeErr(w, http.StatusBadRequest, "this import endpoint is available only in the intranet plane")
		return db.AssetOwnerScope{}, 0, false
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return db.AssetOwnerScope{}, 0, false
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return db.AssetOwnerScope{}, 0, false
	}
	if scope.Kind == "all" {
		writeErr(w, http.StatusBadRequest, "a concrete owner_scope is required")
		return db.AssetOwnerScope{}, 0, false
	}
	return scope, refID, true
}

func writeAssetPlaneImportResult(w http.ResponseWriter, status int, result *db.AssetPlaneApplyResult, err error) {
	if err != nil {
		switch {
		case errors.Is(err, db.ErrAssetPlaneNotFound):
			writeErr(w, http.StatusNotFound, "host not found in this owner scope")
		default:
			writeErr(w, http.StatusBadRequest, assetplane.RedactSecrets(err.Error(), nil))
		}
		return
	}
	writeJSON(w, status, assetplane.RedactJSONValue(map[string]any{
		"ok":     true,
		"result": result,
	}))
}

// importAssetPlaneLocalIdentities ingests host-scoped local accounts/groups.
// Credentials, hashes, tickets, and other secret-bearing fields are dropped by
// the DB layer and never returned in the response.
func (s *Server) importAssetPlaneLocalIdentities(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	scope, refID, ok := s.intranetImportTarget(w, r)
	if !ok {
		return
	}
	var in assetplane.LocalIdentitySnapshot
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+assetplane.RedactSecrets(err.Error(), nil))
		return
	}
	if len(in.Identities) == 0 && !in.Full {
		writeErr(w, http.StatusBadRequest, "identities is required")
		return
	}
	if len(in.Identities) > 5000 {
		writeErr(w, http.StatusBadRequest, "identities accepts at most 5000 entries")
		return
	}
	result, err := store.ApplyLocalIdentitySnapshot(scope.ID, refID, assetplane.SourceRuntime{
		ID: 0, Plane: db.AssetPlaneIntranet, SourceKind: "local_identity", SourceKey: "manual",
	}, &in)
	writeAssetPlaneImportResult(w, http.StatusOK, result, err)
}

// importAssetPlaneNATViews ingests explicit NAT pre-translation evidence for
// one intranet host.
func (s *Server) importAssetPlaneNATViews(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	scope, refID, ok := s.intranetImportTarget(w, r)
	if !ok {
		return
	}
	var in assetplane.NATViewSnapshot
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+assetplane.RedactSecrets(err.Error(), nil))
		return
	}
	if len(in.Views) == 0 && !in.Full {
		writeErr(w, http.StatusBadRequest, "views is required")
		return
	}
	if len(in.Views) > 5000 {
		writeErr(w, http.StatusBadRequest, "views accepts at most 5000 entries")
		return
	}
	result, err := store.ApplyNATViewSnapshot(scope.ID, refID, assetplane.SourceRuntime{
		ID: 0, Plane: db.AssetPlaneIntranet, SourceKind: "nat_view", SourceKey: "manual",
	}, &in)
	writeAssetPlaneImportResult(w, http.StatusOK, result, err)
}

// importAssetPlaneDHCPLeases ingests DHCP address occupancy for one intranet
// host, preserving lease history when addresses are reused.
func (s *Server) importAssetPlaneDHCPLeases(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	scope, refID, ok := s.intranetImportTarget(w, r)
	if !ok {
		return
	}
	var in assetplane.DHCPLeaseSnapshot
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+assetplane.RedactSecrets(err.Error(), nil))
		return
	}
	if len(in.Leases) == 0 && !in.Full {
		writeErr(w, http.StatusBadRequest, "leases is required")
		return
	}
	if len(in.Leases) > 5000 {
		writeErr(w, http.StatusBadRequest, "leases accepts at most 5000 entries")
		return
	}
	result, err := store.ApplyDHCPLeaseSnapshot(scope.ID, refID, assetplane.SourceRuntime{
		ID: 0, Plane: db.AssetPlaneIntranet, SourceKind: "dhcp_lease", SourceKey: "manual",
	}, &in)
	writeAssetPlaneImportResult(w, http.StatusOK, result, err)
}
