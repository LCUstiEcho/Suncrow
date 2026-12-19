package server

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

var assetPlaneExportBaseColumns = []string{
	"ref_id", "kind", "name", "secondary", "scope", "domain", "join_state", "summary",
	"status", "last_seen", "freshness", "has_missing", "critical_roles", "services", "sources",
	"missing_fields", "tags", "facet_a", "facet_b",
}

// assetPlaneExportDetailFields is the whitelist of common object fields flattened
// from the item attrs (the raw object row). Unknown/absent keys export empty.
var assetPlaneExportDetailFields = []string{
	"fqdn", "hostname", "ip_addresses", "mac_addresses", "operating_system",
	"workgroup_name", "username", "upn", "display_name", "account_enabled",
	"is_admin", "roles", "sid", "domain_sid", "netbios",
	"port", "protocol", "transport", "service_name", "product", "version", "auth_method",
	"sub_type", "url", "path", "method", "tech_stack",
	"tenant_id", "verified_domains", "cloud_environment", "sync_status",
	"app_id", "service_principal_id", "consent_state", "credential_status",
	"device_id", "join_type", "management_state", "compliance_state",
}

func assetPlaneExportColumns() []string {
	cols := make([]string, 0, len(assetPlaneExportBaseColumns)+len(assetPlaneExportDetailFields))
	cols = append(cols, assetPlaneExportBaseColumns...)
	cols = append(cols, assetPlaneExportDetailFields...)
	return cols
}

func assetPlaneFieldString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

func assetPlaneBaseExportValues(item db.AssetPlaneItem) []string {
	lastSeen := ""
	if item.LastSeen != nil {
		lastSeen = item.LastSeen.UTC().Format(time.RFC3339)
	}
	return []string{
		strconv.FormatInt(item.RefID, 10), item.Kind, item.Name, item.Secondary,
		item.Scope, item.Domain, item.JoinState, item.Summary, item.Status, lastSeen,
		item.Freshness,
		strconv.FormatBool(item.HasMissing), strings.Join(item.CriticalRoles, ";"),
		strings.Join(item.Services, ";"), strings.Join(item.Sources, ";"),
		strings.Join(item.MissingFields, ";"), strings.Join(item.Tags, ";"),
		item.FacetA, item.FacetB,
	}
}

func assetPlaneExportCSVRow(item db.AssetPlaneItem) []string {
	row := assetPlaneBaseExportValues(item)
	for _, field := range assetPlaneExportDetailFields {
		row = append(row, assetPlaneFieldString(item.Attrs[field]))
	}
	return row
}

func assetPlaneExportJSONRecord(item db.AssetPlaneItem) map[string]any {
	record := map[string]any{
		"ref_id": item.RefID, "kind": item.Kind, "name": item.Name, "secondary": item.Secondary,
		"scope": item.Scope, "domain": item.Domain, "join_state": item.JoinState,
		"summary": item.Summary, "status": item.Status, "last_seen": item.LastSeen,
		"freshness":   item.Freshness,
		"has_missing": item.HasMissing, "critical_roles": item.CriticalRoles,
		"services": item.Services, "sources": item.Sources, "missing_fields": item.MissingFields,
		"tags": item.Tags, "facet_a": item.FacetA, "facet_b": item.FacetB,
	}
	for _, field := range assetPlaneExportDetailFields {
		record[field] = item.Attrs[field]
	}
	return record
}

// GET /api/asset-planes/{plane}/items/export?format=csv|json|xlsx
func (s *Server) exportAssetPlaneItems(w http.ResponseWriter, r *http.Request) {
	store := s.assetPlaneStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if plane != db.AssetPlaneIntranet && plane != db.AssetPlaneCloud {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" && format != "xlsx" {
		writeErr(w, http.StatusBadRequest, "format must be csv, json or xlsx")
		return
	}
	sortKey, orderDir, err := db.NormalizeAssetPlaneSort(q.Get("sort"), q.Get("order"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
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
	}
	if format == "xlsx" {
		s.exportAssetPlaneXLSX(w, store, filter)
		return
	}
	exp, err := store.BeginAssetPlaneExport(filter, assetExportPageSize)
	if err != nil {
		if errors.Is(err, db.ErrInvalidAssetTag) {
			writeErr(w, http.StatusBadRequest, "invalid_tag")
			return
		}
		if errors.Is(err, db.ErrAssetPlaneInvalidFilter) {
			writeErr(w, http.StatusBadRequest, "invalid_filter")
			return
		}
		writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
		return
	}
	defer exp.Close()
	total := exp.Total()
	name := "suncrow-" + plane + "-assets-" + time.Now().UTC().Format("20060102-150405") + "." + format
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	}
	if total > assetExportMaxRows {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	var csvw *csv.Writer
	if format == "csv" {
		_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
		csvw = csv.NewWriter(w)
		_ = csvw.Write(assetPlaneExportColumns())
	} else {
		_, _ = w.Write([]byte("["))
	}
	written := 0
	firstJSON := true
	for written < assetExportMaxRows {
		page, err := exp.NextPage()
		if err != nil || len(page) == 0 {
			break
		}
		for _, item := range page {
			if written >= assetExportMaxRows {
				break
			}
			if format == "csv" {
				_ = csvw.Write(assetPlaneExportCSVRow(item))
			} else {
				raw, err := json.Marshal(assetPlaneExportJSONRecord(item))
				if err == nil {
					if !firstJSON {
						_, _ = w.Write([]byte(","))
					}
					firstJSON = false
					_, _ = w.Write(raw)
				}
			}
			written++
		}
	}
	if format == "csv" {
		csvw.Flush()
	} else {
		_, _ = w.Write([]byte("]"))
	}
}

func (s *Server) exportAssetPlaneXLSX(w http.ResponseWriter, store *db.AssetPlaneStore, filter db.AssetPlaneFilter) {
	kind, err := db.NormalizeAssetPlaneKind(filter.Plane, filter.Type)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_type")
		return
	}
	sheets := db.AssetPlaneKinds(filter.Plane)
	if kind != "" {
		sheets = []string{kind}
	}
	type sheetState struct {
		kind  string
		exp   *db.AssetPlaneExporter
		total int
	}
	states := make([]*sheetState, 0, len(sheets))
	defer func() {
		for _, state := range states {
			_ = state.exp.Close()
		}
	}()
	grandTotal := 0
	for _, sheetKind := range sheets {
		sheetFilter := filter
		sheetFilter.Type = sheetKind
		exp, err := store.BeginAssetPlaneExport(sheetFilter, assetExportPageSize)
		if err != nil {
			if errors.Is(err, db.ErrInvalidAssetTag) {
				writeErr(w, http.StatusBadRequest, "invalid_tag")
			} else if errors.Is(err, db.ErrAssetPlaneInvalidFilter) {
				writeErr(w, http.StatusBadRequest, "invalid_filter")
			} else {
				writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
			}
			return
		}
		states = append(states, &sheetState{kind: sheetKind, exp: exp, total: exp.Total()})
		grandTotal += exp.Total()
	}
	truncated := grandTotal > assetExportXLSXMaxRows

	f := excelize.NewFile()
	defer f.Close()
	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F2937"}},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	labelStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F3F4F6"}},
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	titleStyle, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := f.SetSheetName("Sheet1", "Summary"); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	summary, err := f.NewStreamWriter("Summary")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = summary.SetRow("A1", []any{excelize.Cell{Value: "Suncrow asset plane export", StyleID: titleStyle}})
	_ = summary.SetRow("A2", []any{excelize.Cell{Value: "Plane", StyleID: labelStyle}, filter.Plane})
	_ = summary.SetRow("A3", []any{excelize.Cell{Value: "Owner scope", StyleID: labelStyle}, filter.Owner.Value})
	_ = summary.SetRow("A4", []any{excelize.Cell{Value: "Exported at", StyleID: labelStyle}, time.Now().UTC().Format(time.RFC3339)})
	_ = summary.SetRow("A5", []any{excelize.Cell{Value: "Total items", StyleID: labelStyle}, grandTotal})
	_ = summary.SetRow("A7", []any{
		excelize.Cell{Value: "Kind", StyleID: headerStyle},
		excelize.Cell{Value: "Items", StyleID: headerStyle},
	})
	for i, state := range states {
		_ = summary.SetRow(fmt.Sprintf("A%d", 8+i), []any{state.kind, state.total})
	}
	_ = summary.SetColWidth(1, 1, 18)
	_ = summary.SetColWidth(2, 2, 28)
	if err := summary.Flush(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	columns := assetPlaneExportColumns()
	headerCells := make([]any, len(columns))
	for i, column := range columns {
		headerCells[i] = excelize.Cell{Value: column, StyleID: headerStyle}
	}
	lastCol, err := excelize.ColumnNumberToName(len(columns))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	written := 0
	for _, state := range states {
		if _, err := f.NewSheet(state.kind); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sw, err := f.NewStreamWriter(state.kind)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := sw.SetRow("A1", headerCells); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		rowNumber := 2
		for written < assetExportXLSXMaxRows {
			page, err := state.exp.NextPage()
			if err != nil {
				writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(err.Error(), nil))
				return
			}
			if len(page) == 0 {
				break
			}
			for _, item := range page {
				if written >= assetExportXLSXMaxRows {
					break
				}
				values := assetPlaneBaseExportValues(item)
				cells := make([]any, 0, len(columns))
				for i, value := range values {
					if i == 0 {
						cells = append(cells, item.RefID)
					} else {
						cells = append(cells, value)
					}
				}
				for _, field := range assetPlaneExportDetailFields {
					cells = append(cells, assetPlaneFieldString(item.Attrs[field]))
				}
				if err := sw.SetRow(fmt.Sprintf("A%d", rowNumber), cells); err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				rowNumber++
				written++
			}
		}
		_ = sw.SetColWidth(1, 2, 10)
		_ = sw.SetColWidth(3, 3, 36)
		_ = sw.SetColWidth(4, 8, 20)
		_ = sw.SetColWidth(16, 16, 24)
		_ = sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
		if err := sw.Flush(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		filterEnd := rowNumber - 1
		if filterEnd < 1 {
			filterEnd = 1
		}
		_ = f.AutoFilter(state.kind, fmt.Sprintf("A1:%s%d", lastCol, filterEnd), nil)
	}
	name := "suncrow-" + filter.Plane + "-assets-" + time.Now().UTC().Format("20060102-150405") + ".xlsx"
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	if truncated {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	if err := f.Write(w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
