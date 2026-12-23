package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// assetExportJobFilter is the durable, snake_case snapshot of assetListQuery.
type assetExportJobFilter struct {
	Type         string       `json:"type"`
	Quality      string       `json:"quality,omitempty"`
	DSL          string       `json:"dsl,omitempty"`
	TaskID       int64        `json:"task_id,omitempty"`
	CompanyID    int64        `json:"company_id,omitempty"`
	Unassigned   bool         `json:"unassigned,omitempty"`
	Sort         db.AssetSort `json:"sort"`
	PriorityBand string       `json:"priority_band,omitempty"`
	Scored       *bool        `json:"scored,omitempty"`
	Tag          string       `json:"tag,omitempty"`
	Archived     *bool        `json:"archived,omitempty"`
	Freshness    string       `json:"freshness,omitempty"`
	RelationKind string       `json:"relation_kind,omitempty"`
	HasRelation  *bool        `json:"has_relation,omitempty"`
}

type assetExportJobDisplay struct {
	CompanyID   int64  `json:"company_id,omitempty"`
	CompanyName string `json:"company_name,omitempty"`
	Type        string `json:"type,omitempty"`
	Unassigned  bool   `json:"unassigned,omitempty"`
}

type externalAssetExportJobParams struct {
	Plane   string                `json:"plane"`
	Format  string                `json:"format"`
	Scope   string                `json:"scope"`
	Filter  assetExportJobFilter  `json:"filter"`
	Types   []string              `json:"types,omitempty"`
	Display assetExportJobDisplay `json:"display"`
}

type assetPlaneExportJobFilter struct {
	Owner            db.AssetOwnerScope `json:"owner"`
	Type             string             `json:"type,omitempty"`
	Query            string             `json:"q,omitempty"`
	JoinState        string             `json:"join_state,omitempty"`
	Domain           string             `json:"domain,omitempty"`
	FacetA           string             `json:"facet_a,omitempty"`
	FacetB           string             `json:"facet_b,omitempty"`
	Source           string             `json:"source,omitempty"`
	Tag              string             `json:"tag,omitempty"`
	Missing          *bool              `json:"missing,omitempty"`
	OperatingSystem  string             `json:"operating_system,omitempty"`
	WorkgroupName    string             `json:"workgroup_name,omitempty"`
	Hostname         string             `json:"hostname,omitempty"`
	FQDN             string             `json:"fqdn,omitempty"`
	MissingField     string             `json:"missing_fields,omitempty"`
	IP               string             `json:"ip,omitempty"`
	TenantID         string             `json:"tenant_id,omitempty"`
	ServiceProvider  string             `json:"service_provider,omitempty"`
	CloudEnvironment string             `json:"cloud_environment,omitempty"`
	SyncStatus       string             `json:"sync_status,omitempty"`
	Archived         *bool              `json:"archived,omitempty"`
	Freshness        string             `json:"freshness,omitempty"`
	RelationKind     string             `json:"relation_kind,omitempty"`
	HasRelation      *bool              `json:"has_relation,omitempty"`
	Sort             string             `json:"sort,omitempty"`
	Order            string             `json:"order,omitempty"`
}

type planeAssetExportJobParams struct {
	Plane   string                    `json:"plane"`
	Format  string                    `json:"format"`
	Scope   string                    `json:"scope"`
	Filter  assetPlaneExportJobFilter `json:"filter"`
	Display assetExportJobDisplay     `json:"display"`
}

func assetExportJobFilterFromQuery(aq assetListQuery) assetExportJobFilter {
	return assetExportJobFilter{
		Type: aq.typ, Quality: aq.quality, DSL: aq.dsl, TaskID: aq.taskID,
		CompanyID: aq.companyID, Unassigned: aq.unassigned, Sort: aq.sort,
		PriorityBand: aq.priorityBand, Scored: aq.scored, Tag: aq.tag,
		Archived: aq.archived, Freshness: aq.freshness,
		RelationKind: aq.relationKind, HasRelation: aq.hasRelation,
	}
}

func (f assetExportJobFilter) toAssetListQuery() assetListQuery {
	return assetListQuery{
		typ: f.Type, quality: f.Quality, dsl: f.DSL, taskID: f.TaskID,
		companyID: f.CompanyID, unassigned: f.Unassigned, sort: f.Sort,
		priorityBand: f.PriorityBand, scored: f.Scored, tag: f.Tag,
		archived: f.Archived, freshness: f.Freshness,
		relationKind: f.RelationKind, hasRelation: f.HasRelation,
	}
}

func assetPlaneExportJobFilterFromFilter(filter db.AssetPlaneFilter) assetPlaneExportJobFilter {
	return assetPlaneExportJobFilter{
		Owner: filter.Owner, Type: filter.Type, Query: filter.Query,
		JoinState: filter.JoinState, Domain: filter.Domain, FacetA: filter.FacetA,
		FacetB: filter.FacetB, Source: filter.Source, Tag: filter.Tag,
		Missing: filter.Missing, OperatingSystem: filter.OperatingSystem,
		WorkgroupName: filter.WorkgroupName, Hostname: filter.Hostname,
		FQDN: filter.FQDN, MissingField: filter.MissingField, IP: filter.IP,
		TenantID: filter.TenantID, ServiceProvider: filter.ServiceProvider,
		CloudEnvironment: filter.CloudEnvironment, SyncStatus: filter.SyncStatus,
		Archived: filter.Archived, Freshness: filter.Freshness,
		RelationKind: filter.RelationKind, HasRelation: filter.HasRelation,
		Sort: filter.Sort, Order: filter.Order,
	}
}

func (f assetPlaneExportJobFilter) toAssetPlaneFilter(plane string) db.AssetPlaneFilter {
	return db.AssetPlaneFilter{
		Plane: plane, Owner: f.Owner, Type: f.Type, Query: f.Query,
		JoinState: f.JoinState, Domain: f.Domain, FacetA: f.FacetA, FacetB: f.FacetB,
		Source: f.Source, Tag: f.Tag, Missing: f.Missing,
		OperatingSystem: f.OperatingSystem, WorkgroupName: f.WorkgroupName,
		Hostname: f.Hostname, FQDN: f.FQDN, MissingField: f.MissingField, IP: f.IP,
		TenantID: f.TenantID, ServiceProvider: f.ServiceProvider,
		CloudEnvironment: f.CloudEnvironment, SyncStatus: f.SyncStatus,
		Archived: f.Archived, Freshness: f.Freshness,
		RelationKind: f.RelationKind, HasRelation: f.HasRelation,
		Sort: f.Sort, Order: f.Order,
	}
}

func urlValuesFromStrings(values map[string]string) url.Values {
	out := url.Values{}
	for key, value := range values {
		out.Set(key, value)
	}
	return out
}

func parseAssetPlaneExportParams(q url.Values, plane string, scope db.AssetOwnerScope) (db.AssetPlaneFilter, string, error) {
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" && format != "xlsx" {
		return db.AssetPlaneFilter{}, "", errors.New("format must be csv, json or xlsx")
	}
	archived, err := parseArchivedParam(q.Get("archived"))
	if err != nil {
		return db.AssetPlaneFilter{}, "", errors.New("invalid_archived")
	}
	relationKind, hasRelation, err := parseAssetRelationFilterValues(q)
	if err != nil {
		return db.AssetPlaneFilter{}, "", err
	}
	normalized, err := db.NormalizeAssetPlaneQuery(db.AssetPlaneQueryParams{
		Sort: q.Get("sort"), Order: q.Get("order"), Freshness: q.Get("freshness"),
		Tag: q.Get("tag"), RelationKind: relationKind, HasRelation: hasRelation,
	})
	if err != nil {
		return db.AssetPlaneFilter{}, "", err
	}
	filter := db.AssetPlaneFilter{
		Plane: plane, Owner: scope, Type: strings.TrimSpace(q.Get("type")),
		Query: q.Get("q"), JoinState: q.Get("join_state"), Domain: q.Get("domain"),
		FacetA: q.Get("facet_a"), FacetB: q.Get("facet_b"), Source: q.Get("source"),
		Tag: normalized.Tag, Archived: archived, Freshness: normalized.Freshness,
		RelationKind: normalized.RelationKind, HasRelation: normalized.HasRelation,
		Missing:         parseOptionalBool(q.Get("missing")),
		OperatingSystem: q.Get("operating_system"), WorkgroupName: q.Get("workgroup_name"),
		Hostname: q.Get("hostname"), FQDN: q.Get("fqdn"),
		MissingField: q.Get("missing_fields"), IP: q.Get("ip"),
		TenantID: q.Get("tenant_id"), ServiceProvider: q.Get("service_provider"),
		CloudEnvironment: q.Get("cloud_environment"), SyncStatus: q.Get("sync_status"),
		Sort: normalized.Sort, Order: normalized.Order,
	}
	if _, err := db.NormalizeAssetPlaneKind(plane, filter.Type); err != nil {
		return db.AssetPlaneFilter{}, "", err
	}
	return filter, format, nil
}

func (s *Server) resolveExportOwnerScope(q url.Values, principal *Principal) (db.AssetOwnerScope, int, error) {
	raw := strings.TrimSpace(q.Get("owner_scope"))
	var companyID int64
	if rawCompany := strings.TrimSpace(q.Get("company_id")); rawCompany != "" {
		parsed, err := strconv.ParseInt(rawCompany, 10, 64)
		if err != nil || parsed <= 0 {
			return db.AssetOwnerScope{}, http.StatusBadRequest, errors.New("company_id must be a positive integer")
		}
		companyID = parsed
	}
	unassigned, ok := parseOwnerScopeQueryParam(q.Get("unassigned"))
	if !ok {
		return db.AssetOwnerScope{}, http.StatusBadRequest, errors.New("unassigned must be 0, 1, true or false")
	}
	scope, err := s.assetPlaneStore().ResolveOwnerScope(raw, companyID, unassigned)
	if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
		return db.AssetOwnerScope{}, http.StatusNotFound, errors.New("owner scope not found")
	}
	if err != nil {
		return db.AssetOwnerScope{}, http.StatusBadRequest, errors.New(sanitizeAssetPlaneError(err.Error(), nil))
	}
	if !authorizeAssetPlaneScope(principal, scope) {
		return db.AssetOwnerScope{}, http.StatusForbidden, errors.New("Forbidden")
	}
	return scope, http.StatusOK, nil
}

// POST /api/export-jobs/company-assets
func (s *Server) createCompanyAssetsExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil || s.assetStore() == nil || s.companyStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		CompanyID int64  `json:"company_id"`
		Format    string `json:"format"`
	}
	if !decodeProxyBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id must be a positive integer")
		return
	}
	body.Format = strings.ToLower(strings.TrimSpace(body.Format))
	if body.Format == "" {
		body.Format = "xlsx"
	}
	if body.Format != "xlsx" && body.Format != "csv" && body.Format != "json" {
		writeErr(w, http.StatusBadRequest, "invalid_format")
		return
	}
	company, err := s.companyStore().GetCompany(body.CompanyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	params := map[string]any{
		"company_id": body.CompanyID, "company_name": company.Name, "format": body.Format,
	}
	raw, _ := json.Marshal(params)
	job, err := s.m.pg.ExportJobs().CreateForOwner(r.Context(), "company_assets", body.Format, raw, exportJobOwner(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

// POST /api/export-jobs/assets
func (s *Server) createAssetsExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil || s.assetStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		Plane  string            `json:"plane"`
		Format string            `json:"format"`
		Scope  string            `json:"scope"`
		Query  map[string]string `json:"query"`
		Types  []string          `json:"types"`
	}
	if !decodeProxyBody(w, r, &body) {
		return
	}
	body.Plane = strings.ToLower(strings.TrimSpace(body.Plane))
	if body.Plane == "" {
		body.Plane = db.AssetPlaneExternal
	}
	if body.Query == nil {
		body.Query = map[string]string{}
	}
	q := urlValuesFromStrings(body.Query)
	if strings.TrimSpace(body.Format) != "" {
		q.Set("format", body.Format)
	}
	if len(body.Types) > 0 && q.Get("types") == "" {
		q.Set("types", strings.Join(body.Types, ","))
	}
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" && format != "xlsx" {
		writeErr(w, http.StatusBadRequest, "format must be csv, json or xlsx")
		return
	}
	if body.Scope == "" {
		body.Scope = "filtered"
	}
	if body.Scope != "filtered" && body.Scope != "company" {
		writeErr(w, http.StatusBadRequest, "bad scope")
		return
	}
	var params any
	principal := s.requestPrincipal(r)
	switch body.Plane {
	case db.AssetPlaneExternal:
		aq, err := parseAssetListQuery(q)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Scope == "company" && (aq.companyID <= 0 || aq.typ != "" || aq.unassigned) {
			writeErr(w, http.StatusBadRequest, "scope=company requires company_id and no type or unassigned filter")
			return
		}
		var types []string
		if aq.typ != "" {
			types = []string{aq.typ}
		} else if format == "xlsx" || format == "csv" {
			sheets, err := selectedAssetXLSXSheets(q.Get("types"))
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			for _, sheet := range sheets {
				types = append(types, sheet.Type)
			}
			if format == "xlsx" && aq.companyID <= 0 {
				writeErr(w, http.StatusBadRequest, "company_id or type is required for xlsx export")
				return
			}
			if format == "csv" && aq.companyID <= 0 && aq.unassigned && strings.TrimSpace(q.Get("types")) == "" {
				types = nil
			}
		}
		display := assetExportJobDisplay{
			CompanyID: aq.companyID, Type: aq.typ, Unassigned: aq.unassigned,
		}
		if aq.companyID > 0 {
			company, err := s.companyStore().GetCompany(aq.companyID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if company == nil {
				writeErr(w, http.StatusNotFound, "company not found")
				return
			}
			display.CompanyName = company.Name
		}
		params = externalAssetExportJobParams{
			Plane: body.Plane, Format: format, Scope: body.Scope,
			Filter: assetExportJobFilterFromQuery(aq), Types: types, Display: display,
		}
	case db.AssetPlaneIntranet, db.AssetPlaneCloud:
		if body.Scope == "company" && format == "xlsx" {
			// allowed: scope validation is only an external special case
		}
		scope, status, err := s.resolveExportOwnerScope(q, principal)
		if err != nil {
			writeErr(w, status, err.Error())
			return
		}
		filter, parsedFormat, err := parseAssetPlaneExportParams(q, body.Plane, scope)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		jobParams := planeAssetExportJobParams{
			Plane: body.Plane, Format: parsedFormat, Scope: body.Scope,
			Filter: assetPlaneExportJobFilterFromFilter(filter),
			Display: assetExportJobDisplay{
				Type: filter.Type, Unassigned: scope.Kind == "unassigned",
			},
		}
		if scope.CompanyID != nil {
			jobParams.Display.CompanyID = *scope.CompanyID
		}
		jobParams.Display.CompanyName = scope.CompanyName
		params = jobParams
	default:
		writeErr(w, http.StatusBadRequest, "plane must be external, intranet or cloud")
		return
	}
	raw, err := json.Marshal(params)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().CreateForOwner(r.Context(), "assets", format, raw, exportJobOwner(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
