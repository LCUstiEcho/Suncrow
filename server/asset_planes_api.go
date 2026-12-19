package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

func (s *Server) assetPlaneStore() *db.AssetPlaneStore {
	if s.m.pg == nil {
		return nil
	}
	return s.m.pg.AssetPlanes()
}

// authorizeAssetPlaneScope enforces the current global-role model: viewing
// company and all scopes needs View, while the synthetic unassigned bucket
// additionally needs Operate or a policy/system administrator capability.
// Enterprise-level ACLs are not present in this architecture yet.
func authorizeAssetPlaneScope(principal *Principal, scope db.AssetOwnerScope) bool {
	if scope.Kind == "unassigned" {
		if principal == nil {
			return false
		}
		permissions := principal.Permissions()
		return permissions.Has(perm.View) &&
			(permissions.Has(perm.Operate) || permissions.Has(perm.ApprovePolicy) || permissions.Has(perm.SystemAdmin))
	}
	if principal != nil && !principal.Permissions().Has(perm.View) {
		return false
	}
	return true
}

func parseOwnerScopeQueryParam(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	default:
		return false, false
	}
}

func parseOwnerScopeQuery(r *http.Request) (raw string, companyID int64, unassigned bool, err error) {
	q := r.URL.Query()
	raw = strings.TrimSpace(q.Get("owner_scope"))
	if rawCompany := strings.TrimSpace(q.Get("company_id")); rawCompany != "" {
		companyID, err = strconv.ParseInt(rawCompany, 10, 64)
		if err != nil || companyID <= 0 {
			return "", 0, false, errors.New("company_id must be a positive integer")
		}
	}
	var ok bool
	unassigned, ok = parseOwnerScopeQueryParam(q.Get("unassigned"))
	if !ok {
		return "", 0, false, errors.New("unassigned must be 0, 1, true or false")
	}
	return raw, companyID, unassigned, nil
}

func (s *Server) ownerScopeForRequest(w http.ResponseWriter, r *http.Request) (db.AssetOwnerScope, bool) {
	raw, companyID, unassigned, err := parseOwnerScopeQuery(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return db.AssetOwnerScope{}, false
	}
	scope, err := s.assetPlaneStore().ResolveOwnerScope(raw, companyID, unassigned)
	if err != nil {
		if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
			writeErr(w, http.StatusNotFound, "owner scope not found")
		} else {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return db.AssetOwnerScope{}, false
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), scope) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return db.AssetOwnerScope{}, false
	}
	return scope, true
}

func (s *Server) assetPlaneOverview(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	out, err := store.Overview(plane, scope)
	if err != nil {
		if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		} else {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(out))
}

func parseOptionalBool(raw string) *bool {
	if raw == "" {
		return nil
	}
	if raw == "1" || strings.EqualFold(raw, "true") {
		v := true
		return &v
	}
	if raw == "0" || strings.EqualFold(raw, "false") {
		v := false
		return &v
	}
	return nil
}

// parseAssetRelationFilterQuery validates the shared relation filters used by
// every plane list and export handler.
func parseAssetRelationFilterQuery(r *http.Request) (string, *bool, error) {
	return parseAssetRelationFilterValues(r.URL.Query())
}

func parseAssetRelationFilterValues(q url.Values) (string, *bool, error) {
	kind := strings.TrimSpace(q.Get("relation_kind"))
	if kind != "" && !db.ValidAssetRelationKind(kind) {
		return "", nil, errors.New("invalid_relation_kind")
	}
	raw := strings.ToLower(strings.TrimSpace(q.Get("has_relation")))
	var hasRelation *bool
	switch raw {
	case "":
	case "1", "true":
		value := true
		hasRelation = &value
	case "0", "false":
		value := false
		hasRelation = &value
	default:
		return "", nil, errors.New("invalid_has_relation")
	}
	return kind, hasRelation, nil
}

func parseIncludeRejectedQuery(r *http.Request) (bool, error) {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_rejected")))
	switch raw {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, errors.New("invalid_include_rejected")
	}
}

func (s *Server) listAssetPlaneItems(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	sortKey, orderDir, sortErr := db.NormalizeAssetPlaneSort(q.Get("sort"), q.Get("order"))
	if sortErr != nil {
		writeErr(w, http.StatusBadRequest, sortErr.Error())
		return
	}
	tag, tagErr := db.ValidateAssetTagFilter(q.Get("tag"))
	if tagErr != nil {
		writeErr(w, http.StatusBadRequest, "invalid_tag")
		return
	}
	archived, archivedErr := parseArchivedParam(q.Get("archived"))
	if archivedErr != nil {
		writeErr(w, http.StatusBadRequest, "invalid_archived")
		return
	}
	freshness, freshnessErr := db.ParseAssetFreshness(q.Get("freshness"))
	if freshnessErr != nil {
		writeErr(w, http.StatusBadRequest, "invalid_freshness")
		return
	}
	relationKind, hasRelation, relationErr := parseAssetRelationFilterQuery(r)
	if relationErr != nil {
		writeErr(w, http.StatusBadRequest, relationErr.Error())
		return
	}
	limit := atoiDefault(q.Get("limit"), 50)
	offset := atoiDefault(q.Get("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	if offset > maxAssetListOffset {
		writeErr(w, http.StatusBadRequest, "offset_limit_exceeded")
		return
	}
	filter := db.AssetPlaneFilter{
		Plane:            plane,
		Owner:            scope,
		Type:             q.Get("type"),
		Query:            q.Get("q"),
		JoinState:        q.Get("join_state"),
		Domain:           q.Get("domain"),
		FacetA:           q.Get("facet_a"),
		FacetB:           q.Get("facet_b"),
		Source:           q.Get("source"),
		Tag:              tag,
		Archived:         archived,
		Freshness:        freshness,
		RelationKind:     relationKind,
		HasRelation:      hasRelation,
		Missing:          parseOptionalBool(q.Get("missing")),
		OperatingSystem:  q.Get("operating_system"),
		WorkgroupName:    q.Get("workgroup_name"),
		Hostname:         q.Get("hostname"),
		FQDN:             q.Get("fqdn"),
		MissingField:     q.Get("missing_fields"),
		IP:               q.Get("ip"),
		TenantID:         q.Get("tenant_id"),
		ServiceProvider:  q.Get("service_provider"),
		CloudEnvironment: q.Get("cloud_environment"),
		SyncStatus:       q.Get("sync_status"),
		Sort:             sortKey,
		Order:            orderDir,
		Limit:            limit,
		Offset:           offset,
	}
	result, err := store.ListItems(filter)
	if err != nil {
		if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		} else if errors.Is(err, db.ErrInvalidAssetTag) {
			writeErr(w, http.StatusBadRequest, "invalid_tag")
		} else if errors.Is(err, db.ErrAssetPlaneInvalidFilter) {
			writeErr(w, http.StatusBadRequest, "invalid_filter")
		} else {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	if q.Get("facets") != "0" {
		facets, err := store.Facets(filter)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
			return
		}
		result.Facets = facets
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(result))
}

func (s *Server) getAssetPlaneItem(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	includeRejected, includeErr := parseIncludeRejectedQuery(r)
	if includeErr != nil {
		writeErr(w, http.StatusBadRequest, includeErr.Error())
		return
	}
	detail, err := store.DetailWithOptions(r.PathValue("plane"), scope, refID, db.AssetPlaneDetailOptions{
		IncludeRejectedRelations: includeRejected,
	})
	if err != nil {
		if errors.Is(err, db.ErrAssetPlaneNotFound) {
			writeErr(w, http.StatusNotFound, "asset not found")
		} else if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		} else {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	writeJSON(w, http.StatusOK, redactAssetPlaneDetail(detail))
}

func (s *Server) assetPlaneItemFieldProvenance(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	provenance, err := store.FieldProvenance(r.PathValue("plane"), scope, refID)
	if err != nil {
		if errors.Is(err, db.ErrAssetPlaneNotFound) {
			writeErr(w, http.StatusNotFound, "asset not found")
		} else if strings.HasPrefix(err.Error(), "invalid asset plane") {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		} else {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(provenance))
}

// GET /api/asset-planes/{plane}/items/{refId}/links
func (s *Server) assetPlaneItemLinks(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	assets := s.assetStore()
	if store == nil || assets == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	visible, err := store.PlaneItemVisible(plane, scope, refID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	if !visible {
		writeErr(w, http.StatusNotFound, "asset not found")
		return
	}
	// Relations of a merged ref were rewritten onto its final target.
	linkRefID, err := store.ResolveMergedRef(plane, refID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	includeRejected, includeErr := parseIncludeRejectedQuery(r)
	if includeErr != nil {
		writeErr(w, http.StatusBadRequest, includeErr.Error())
		return
	}
	links, err := assets.AssetLinksForRefScoped(linkRefID, nil, scope, includeRejected)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(links))
}

// GET /api/asset-planes/{plane}/items/{refId}/screenshot
//
// Viewer-accessible screenshot for an intranet app. The item is resolved
// through the owner-scope visibility rules first, so the route never exposes
// artifacts from other companies or other item types. The generic
// /api/scan/artifacts/{id}/download route keeps its stricter Operate policy.
func (s *Server) assetPlaneItemScreenshot(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	scanStore := s.scanStore()
	if store == nil || scanStore == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := r.PathValue("plane")
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	artifactID, err := store.IntranetAppScreenshotArtifact(plane, scope, refID)
	if err != nil {
		if errors.Is(err, db.ErrAssetPlaneNotFound) {
			writeErr(w, http.StatusNotFound, "screenshot not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	artifact, err := scanStore.GetScanArtifact(artifactID)
	if errors.Is(err, db.ErrScanArtifactNotFound) {
		writeErr(w, http.StatusNotFound, "screenshot not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	if artifact.Kind != "screenshot" {
		writeErr(w, http.StatusNotFound, "screenshot not found")
		return
	}
	s.serveScanArtifactResponse(w, r, artifact)
}

func (s *Server) reassignAssetPlaneOwner(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	current, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		OwnerScope string `json:"owner_scope"`
		CompanyID  int64  `json:"company_id"`
		Unassigned bool   `json:"unassigned"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	target, err := store.ResolveOwnerScope(req.OwnerScope, req.CompanyID, req.Unassigned)
	if err != nil {
		if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
			writeErr(w, http.StatusNotFound, "owner scope not found")
		} else {
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	if target.Kind == "all" {
		writeErr(w, http.StatusBadRequest, "target owner scope must be a company or unassigned")
		return
	}
	if r.PathValue("plane") == db.AssetPlaneIntranet && target.Kind != "company" {
		writeErr(w, http.StatusBadRequest, db.ErrIntranetCompanyRequired.Error())
		return
	}
	if r.PathValue("plane") == db.AssetPlaneCloud && target.Kind != "company" {
		writeErr(w, http.StatusBadRequest, db.ErrCloudCompanyRequired.Error())
		return
	}
	detail, err := store.ReassignOwner(r.PathValue("plane"), current, refID, target, s.approver(r))
	if err != nil {
		switch {
		case errors.Is(err, db.ErrAssetPlaneNotFound):
			writeErr(w, http.StatusNotFound, "asset not found")
		case errors.Is(err, db.ErrAssetOwnerScopeNotFound):
			writeErr(w, http.StatusNotFound, "owner scope not found")
		case errors.Is(err, db.ErrAssetPlaneOwnerConflict):
			writeErr(w, http.StatusConflict, sanitizeAssetPlaneError(err.Error(), nil))
		case errors.Is(err, db.ErrIntranetCompanyRequired), errors.Is(err, db.ErrCloudCompanyRequired):
			writeErr(w, http.StatusBadRequest, err.Error())
		case strings.HasPrefix(err.Error(), "invalid asset plane"):
			writeErr(w, http.StatusBadRequest, sanitizeAssetPlaneError(err.Error(), nil))
		default:
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		}
		return
	}
	writeJSON(w, http.StatusOK, redactAssetPlaneDetail(detail))
}

func redactAssetPlaneDetail(detail *db.AssetPlaneDetail) any {
	if detail != nil {
		for i := range detail.Observations {
			detail.Observations[i].Evidence = nil
		}
	}
	return assetplane.RedactJSONValue(detail)
}
