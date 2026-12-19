package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
)

func (t *ToolSet) assetPlaneStoreForTask() (*db.AssetPlaneStore, error) {
	if t.as == nil {
		return nil, errors.New("asset-plane tools are not enabled: AssetStore is not initialized")
	}
	if t.taskID <= 0 {
		return nil, errors.New("asset-plane tools require a task context: they only read the approved company scope of the current task")
	}
	store := t.as.AssetPlanes()
	if store == nil {
		return nil, errors.New("asset-plane store is not available")
	}
	return store, nil
}

func (t *ToolSet) resolveTaskAssetPlaneScope(store *db.AssetPlaneStore, companyID int64) (db.AssetOwnerScope, error) {
	allowed, err := t.as.TaskApprovedCompanyIDs(t.taskID)
	if err != nil {
		return db.AssetOwnerScope{}, err
	}
	if len(allowed) == 0 {
		return db.AssetOwnerScope{}, errors.New("this task has no operator-approved company scope; resource-plane assets are not readable from this task")
	}
	if companyID <= 0 {
		if len(allowed) != 1 {
			return db.AssetOwnerScope{}, errors.New("this task covers multiple approved companies; pass company_id explicitly (only approved companies are readable)")
		}
		companyID = allowed[0]
	} else {
		found := false
		for _, id := range allowed {
			if id == companyID {
				found = true
				break
			}
		}
		if !found {
			return db.AssetOwnerScope{}, errors.New("company_id is outside this task's approved company scope")
		}
	}
	return store.ResolveOwnerScope("", companyID, false)
}

func redactAssetPlaneValue(value any) any {
	return assetplane.RedactJSONValue(value)
}

func redactAssetPlaneText(message string) string {
	return assetplane.RedactSecretPatterns(message, nil)
}

func assetPlaneToolError(err error) actool.Result {
	return actool.Errorf(redactAssetPlaneText(err.Error()))
}

func (t *ToolSet) getAssetPlaneOverview() actool.CoreTool {
	return readTool(
		"get_asset_plane_overview",
		"Read the approved company's intranet or cloud resource-plane overview: type counts, join states, missing-field count, network scopes, source health and capability states. Read-only. Uses only the current task's operator-approved company scope; unassigned and cross-company scopes are never readable here.",
		obj(map[string]any{
			"plane":      str("Resource plane: intranet or cloud."),
			"company_id": intp("Optional company id; required when this task covers multiple approved companies."),
		}, "plane"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Plane     string `json:"plane"`
				CompanyID int64  `json:"company_id"`
			}
			_ = json.Unmarshal(in, &a)
			store, err := t.assetPlaneStoreForTask()
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			scope, err := t.resolveTaskAssetPlaneScope(store, a.CompanyID)
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			overview, err := store.Overview(strings.TrimSpace(a.Plane), scope)
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			return jsonResult(redactAssetPlaneValue(overview))
		},
	)
}

func (t *ToolSet) searchAssetPlane() actool.CoreTool {
	return readTool(
		"search_asset_plane",
		"Search intranet hosts/AD domains/identities/services/apps/endpoints or cloud tenants/identities/apps/devices in one resource plane. Read-only. Returns stable ref_id values usable with get_asset_plane_item and report_finding.asset_ref_ids. Scoped strictly to the current task's operator-approved company.",
		obj(map[string]any{
			"plane":         str("Resource plane: intranet or cloud."),
			"company_id":    intp("Optional company id; required when this task covers multiple approved companies."),
			"type":          str("Optional item kind filter, e.g. host|service|ad_domain|identity|app|endpoint|aad_tenant|identity_principal|app_sp|device."),
			"q":             str("Fuzzy search text."),
			"join_state":    str("Optional intranet join-state filter."),
			"domain":        str("Optional AD domain / workgroup filter."),
			"facet_a":       str("Optional primary facet value."),
			"facet_b":       str("Optional secondary facet value."),
			"source":        str("Optional observation source filter."),
			"missing":       map[string]any{"type": "boolean", "description": "Filter to items with or without missing fields."},
			"freshness":     str("Optional freshness bucket: active, aging or stale."),
			"tag":           str("Optional tag filter."),
			"relation_kind": str("Optional relation kind filter: only items that have at least one visible relation of this kind (e.g. trusts, contains, member_of, synced_from)."),
			"has_relation":  map[string]any{"type": "boolean", "description": "Filter to items with (true) or without (false) any visible cross-plane relation."},
			"sort":          str("Optional sort: last_seen, name or missing (default last_seen)."),
			"order":         str("Optional sort direction: asc or desc."),
			"limit":         intp("Page size, default 20, max 50."),
			"offset":        intp("Pagination offset, default 0."),
		}, "plane"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Plane        string `json:"plane"`
				CompanyID    int64  `json:"company_id"`
				Type         string `json:"type"`
				Query        string `json:"q"`
				JoinState    string `json:"join_state"`
				Domain       string `json:"domain"`
				FacetA       string `json:"facet_a"`
				FacetB       string `json:"facet_b"`
				Source       string `json:"source"`
				Missing      *bool  `json:"missing"`
				Freshness    string `json:"freshness"`
				Tag          string `json:"tag"`
				RelationKind string `json:"relation_kind"`
				HasRelation  *bool  `json:"has_relation"`
				Sort         string `json:"sort"`
				Order        string `json:"order"`
				Limit        int    `json:"limit"`
				Offset       int    `json:"offset"`
			}
			_ = json.Unmarshal(in, &a)
			store, err := t.assetPlaneStoreForTask()
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			scope, err := t.resolveTaskAssetPlaneScope(store, a.CompanyID)
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			limit := a.Limit
			if limit <= 0 {
				limit = 20
			}
			if limit > 50 {
				limit = 50
			}
			offset := a.Offset
			if offset < 0 {
				offset = 0
			}
			normalized, err := db.NormalizeAssetPlaneQuery(db.AssetPlaneQueryParams{
				Sort:         a.Sort,
				Order:        a.Order,
				Freshness:    a.Freshness,
				Tag:          a.Tag,
				RelationKind: a.RelationKind,
				HasRelation:  a.HasRelation,
			})
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			list, err := store.ListItems(db.AssetPlaneFilter{
				Plane:        strings.TrimSpace(a.Plane),
				Owner:        scope,
				Type:         strings.TrimSpace(a.Type),
				Query:        strings.TrimSpace(a.Query),
				JoinState:    strings.TrimSpace(a.JoinState),
				Domain:       strings.TrimSpace(a.Domain),
				FacetA:       strings.TrimSpace(a.FacetA),
				FacetB:       strings.TrimSpace(a.FacetB),
				Source:       strings.TrimSpace(a.Source),
				Missing:      a.Missing,
				Freshness:    normalized.Freshness,
				Tag:          normalized.Tag,
				RelationKind: normalized.RelationKind,
				HasRelation:  normalized.HasRelation,
				Sort:         normalized.Sort,
				Order:        normalized.Order,
				Limit:        limit,
				Offset:       offset,
			})
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			return jsonResult(redactAssetPlaneValue(list))
		},
	)
}

func (t *ToolSet) getAssetPlaneItem() actool.CoreTool {
	return readTool(
		"get_asset_plane_item",
		"Read one intranet or cloud resource item by ref_id: normalized summary, structured fields and cross-plane relations. Observation evidence and credential-like values are removed. Read-only and scoped strictly to the current task's operator-approved company.",
		obj(map[string]any{
			"plane":      str("Resource plane: intranet or cloud."),
			"ref_id":     intp("Stable asset ref_id returned by search_asset_plane."),
			"company_id": intp("Optional company id; required when this task covers multiple approved companies."),
		}, "plane", "ref_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Plane     string `json:"plane"`
				RefID     int64  `json:"ref_id"`
				CompanyID int64  `json:"company_id"`
			}
			_ = json.Unmarshal(in, &a)
			if a.RefID <= 0 {
				return actool.Errorf("ref_id must be positive"), nil
			}
			store, err := t.assetPlaneStoreForTask()
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			scope, err := t.resolveTaskAssetPlaneScope(store, a.CompanyID)
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			detail, err := store.Detail(strings.TrimSpace(a.Plane), scope, a.RefID)
			if err != nil {
				return assetPlaneToolError(err), nil
			}
			for i := range detail.Observations {
				detail.Observations[i].Evidence = nil
			}
			return jsonResult(redactAssetPlaneValue(detail))
		},
	)
}
