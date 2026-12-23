package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"github.com/LCUstiEcho/suncrow/db"
)

const assetExportFieldSchema = "asset_export_v2"

type exportBuildMeta struct {
	TotalCount    int            `json:"total_count"`
	ExportedCount int            `json:"exported_count"`
	Truncated     bool           `json:"truncated"`
	Planes        map[string]int `json:"planes,omitempty"`
	FieldSchema   string         `json:"field_schema,omitempty"`
}

type exportProgressFunc func(done, total int) error

type assetExportColumn struct {
	Name string
	Key  string
}

var externalExportPrefix = []string{
	"id", "type", "company_id", "domain", "root_domain", "ip", "port", "url",
	"service_type", "service_name", "status_code", "page_title", "technologies",
	"web_server", "cdn_name", "jarm", "country_code", "source_kind", "source_ref",
	"screenshot_artifact_id", "last_seen", "freshness", "first_seen",
}

func assetJSONFields(value any, prefix string, seen map[string]bool, out *[]assetExportColumn) {
	t := reflect.TypeOf(value)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := strings.Split(field.Tag.Get("json"), ",")[0]
		if tag == "-" || tag == "" {
			continue
		}
		if !seen[tag] {
			seen[tag] = true
			*out = append(*out, assetExportColumn{Name: tag, Key: tag})
		}
	}
}

var externalAssetExportColumnsV2 = func() []assetExportColumn {
	out := make([]assetExportColumn, 0, 70)
	seen := map[string]bool{}
	for _, name := range externalExportPrefix {
		seen[name] = true
		out = append(out, assetExportColumn{Name: name, Key: name})
	}
	assetJSONFields(db.Asset{}, "", seen, &out)
	if !seen["additional_json"] {
		out = append(out, assetExportColumn{Name: "additional_json", Key: "additional_json"})
	}
	return out
}()

var externalCSVIdentifiers = map[string]bool{
	"id": true, "company_id": true, "task_source_node_id": true,
	"screenshot_artifact_id": true, "owner_scope_id": true,
}

var numericExportColumns = map[string]bool{
	"port": true, "status_code": true, "content_length": true,
	"screenshot_attempts": true, "probe_attempts": true, "source_count": true,
	"trust_count": true, "domain_controller_count": true,
	"adcs_authority_count": true, "ad_identity_count": true,
	"external_tenant_count": true, "local_identity_count": true,
	"local_admin_count": true, "federation_config_count": true,
}

func decodeUseNumber(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return map[string]any{}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var out map[string]any
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func externalAssetExportRecord(asset *db.Asset) (map[string]any, error) {
	raw, err := json.Marshal(asset)
	if err != nil {
		return nil, err
	}
	record, err := decodeUseNumber(raw)
	if err != nil {
		return nil, err
	}
	for key, value := range asset.ExportRaw {
		trimmed := bytes.TrimSpace(value)
		if len(trimmed) == 0 || string(trimmed) == "null" {
			continue
		}
		decoder := json.NewDecoder(bytes.NewReader(trimmed))
		decoder.UseNumber()
		var decoded any
		if err := decoder.Decode(&decoded); err == nil {
			record[key] = decoded
		}
	}
	unknown := map[string]any{}
	for key, value := range record {
		if key == "additional_json" {
			continue
		}
		known := false
		for _, column := range externalAssetExportColumnsV2 {
			if column.Key == key {
				known = true
				break
			}
		}
		if !known {
			unknown[key] = value
		}
	}
	if len(unknown) > 0 {
		record["additional_json"] = unknown
	}
	for _, column := range externalAssetExportColumnsV2 {
		if _, ok := record[column.Key]; !ok {
			record[column.Key] = nil
		}
	}
	return record, nil
}

func planeAttrsForExport(item db.AssetPlaneItem) (map[string]any, error) {
	if len(item.AttrsRaw) > 0 {
		return decodeUseNumber(item.AttrsRaw)
	}
	raw, err := json.Marshal(item.Attrs)
	if err != nil {
		return nil, err
	}
	return decodeUseNumber(raw)
}

func structuredExportValue(value any) (string, bool) {
	switch value.(type) {
	case nil:
		return "", false
	case string, bool, json.Number, float64, float32, int, int64, uint64, fmt.Stringer:
		return "", false
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		return string(raw), true
	}
}

func exportValueString(value any) string {
	if structured, ok := structuredExportValue(value); ok {
		return structured
	}
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 32)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	default:
		raw, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// Guard a text cell against spreadsheet formula execution while keeping a
// reversible convention: every output text cell starting with U+0027 has had
// one escape apostrophe added.
func spreadsheetCSVText(value string) string {
	if value == "" {
		return value
	}
	if strings.HasPrefix(value, "'") {
		return "'" + value
	}
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}

func unguardSpreadsheetCSVText(value string) string {
	if strings.HasPrefix(value, "'") {
		return value[1:]
	}
	return value
}

func externalCSVRow(record map[string]any) []string {
	row := make([]string, 0, len(externalAssetExportColumnsV2))
	for _, column := range externalAssetExportColumnsV2 {
		value := exportValueString(record[column.Key])
		if !numericExportColumns[column.Key] {
			value = spreadsheetCSVText(value)
		}
		row = append(row, value)
	}
	return row
}

func externalXLSXRow(record map[string]any) []any {
	row := make([]any, 0, len(externalAssetExportColumnsV2))
	for _, column := range externalAssetExportColumnsV2 {
		value := record[column.Key]
		if text, structured := structuredExportValue(value); structured {
			row = append(row, text)
			continue
		}
		if numericExportColumns[column.Key] {
			switch typed := value.(type) {
			case json.Number:
				if n, err := strconv.ParseInt(typed.String(), 10, 64); err == nil {
					row = append(row, n)
					continue
				}
				if f, err := strconv.ParseFloat(typed.String(), 64); err == nil {
					row = append(row, f)
					continue
				}
			}
		}
		if externalCSVIdentifiers[column.Key] {
			row = append(row, exportValueString(value))
			continue
		}
		row = append(row, exportValueString(value))
	}
	return row
}

func writeCSVHeader(w *csv.Writer, columns []assetExportColumn) error {
	header := make([]string, len(columns))
	for i, column := range columns {
		header[i] = column.Name
	}
	return w.Write(header)
}

var assetPlaneExportAdditionalFields = []string{
	"subtype", "screenshot_artifact_id", "archived_at", "archived_by", "archive_reason",
	"owner_scope_id", "owner_scope_kind", "company_id", "company_name", "unassigned",
	"additional_json", "attrs_extra_json",
}

var assetPlaneExtraExplicitFields = []string{
	"domain_controller_count", "domain_controllers", "forest_root_domain", "forest_name",
	"trust_count", "trust_partners", "adcs_authority_count", "auth_services",
	"permissions_summary", "credential_expires_at", "identity_subtype", "roles_groups",
	"related_objects", "service_subtype", "origin_sync",
}

func planeColumnNamesV2() ([]string, map[string]bool) {
	names := make([]string, 0, 100)
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, name := range assetPlaneExportBaseColumns {
		add(name)
	}
	for _, name := range assetPlaneExportDetailFields {
		add(name)
	}
	for _, name := range assetPlaneExtraExplicitFields {
		add(name)
	}
	for _, name := range assetPlaneExportAdditionalFields {
		add(name)
	}
	return names, seen
}

func planeExplicitAttrSet(topLevel map[string]bool) map[string]bool {
	covered := map[string]bool{}
	for _, name := range assetPlaneExportDetailFields {
		if !topLevel[name] {
			covered[name] = true
		}
	}
	for _, name := range assetPlaneExtraExplicitFields {
		if !topLevel[name] {
			covered[name] = true
		}
	}
	return covered
}

func planeTopLevelExportMap(item db.AssetPlaneItem) (map[string]any, error) {
	raw, err := json.Marshal(item)
	if err != nil {
		return nil, err
	}
	record, err := decodeUseNumber(raw)
	if err != nil {
		return nil, err
	}
	attrs, err := planeAttrsForExport(item)
	if err != nil {
		return nil, err
	}
	record["attrs"] = attrs
	for _, key := range assetPlaneExportDetailFields {
		if _, exists := record[key]; !exists {
			if value, ok := attrs[key]; ok {
				record[key] = value
			}
		}
	}
	return record, nil
}

func planeExportCells(item db.AssetPlaneItem) (map[string]any, error) {
	top, err := planeTopLevelExportMap(item)
	if err != nil {
		return nil, err
	}
	attrs, err := planeAttrsForExport(item)
	if err != nil {
		return nil, err
	}
	reservedTopLevel := map[string]bool{}
	for _, name := range assetPlaneExportBaseColumns {
		reservedTopLevel[name] = true
	}
	for _, name := range assetPlaneExportAdditionalFields {
		reservedTopLevel[name] = true
	}
	covered := planeExplicitAttrSet(reservedTopLevel)
	extra := map[string]any{}
	for key, value := range attrs {
		if !covered[key] {
			extra[key] = value
		}
	}
	cells := map[string]any{}
	for key, value := range top {
		cells[key] = value
	}
	for _, key := range assetPlaneExportDetailFields {
		cells[key] = attrs[key]
	}
	for _, key := range assetPlaneExtraExplicitFields {
		cells[key] = attrs[key]
	}
	additional := map[string]any{}
	coveredTop := map[string]bool{
		"attrs": true, "additional_json": true, "attrs_extra_json": true,
	}
	for _, column := range planeExportColumns() {
		coveredTop[column.Key] = true
	}
	for key, value := range top {
		if !coveredTop[key] {
			additional[key] = value
		}
	}
	cells["additional_json"] = additional
	cells["attrs_extra_json"] = extra
	return cells, nil
}

func planeCSVRow(cells map[string]any, columns []assetExportColumn) []string {
	row := make([]string, 0, len(columns))
	for _, column := range columns {
		value := exportValueString(cells[column.Key])
		if !numericExportColumns[column.Key] {
			value = spreadsheetCSVText(value)
		}
		row = append(row, value)
	}
	return row
}

func planeXLSXRow(cells map[string]any, columns []assetExportColumn) []any {
	row := make([]any, 0, len(columns))
	for _, column := range columns {
		value := cells[column.Key]
		if text, structured := structuredExportValue(value); structured {
			row = append(row, text)
			continue
		}
		if numericExportColumns[column.Key] {
			if number, ok := value.(json.Number); ok {
				if n, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
					row = append(row, n)
					continue
				}
			}
		}
		row = append(row, exportValueString(value))
	}
	return row
}

func planeExportColumns() []assetExportColumn {
	names, _ := planeColumnNamesV2()
	out := make([]assetExportColumn, 0, len(names))
	for _, name := range names {
		out = append(out, assetExportColumn{Name: name, Key: name})
	}
	return out
}
