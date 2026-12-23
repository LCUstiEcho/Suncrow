package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestExternalExportColumnsCoverEveryAssetJSONField(t *testing.T) {
	columns := map[string]bool{}
	for _, column := range externalAssetExportColumnsV2 {
		columns[column.Key] = true
	}
	typ := reflect.TypeOf(db.Asset{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		if !columns[name] {
			t.Errorf("db.Asset JSON field %q is missing from external export columns", name)
		}
	}
}

func TestExternalExportRecordPreservesLargeNumbersAndMissingKeys(t *testing.T) {
	asset := &db.Asset{
		ID: 7,
		ExportRaw: map[string]json.RawMessage{
			"extra": json.RawMessage(`{"snowflake": 900719925474099312345}`),
		},
	}
	record, err := externalAssetExportRecord(asset)
	if err != nil {
		t.Fatal(err)
	}
	extra, ok := record["extra"].(map[string]any)
	if !ok {
		t.Fatalf("extra = %#v", record["extra"])
	}
	number, ok := extra["snowflake"].(json.Number)
	if !ok || number.String() != "900719925474099312345" {
		t.Fatalf("large number = %#v", extra["snowflake"])
	}
	if _, ok := record["domain"]; !ok {
		t.Fatal("omitempty field must still be present in export records")
	}
}

func TestSpreadsheetCSVGuardIsReversible(t *testing.T) {
	for _, value := range []string{"=cmd|' /C calc'!A0", "+SUM(1,2)", "-1+1", "@user", "'quoted", "plain"} {
		guarded := spreadsheetCSVText(value)
		if strings.HasPrefix(value, "=") || strings.HasPrefix(value, "+") ||
			strings.HasPrefix(value, "-") || strings.HasPrefix(value, "@") || strings.HasPrefix(value, "'") {
			if !strings.HasPrefix(guarded, "'") {
				t.Fatalf("%q was not guarded: %q", value, guarded)
			}
		}
		if got := unguardSpreadsheetCSVText(guarded); got != value {
			t.Fatalf("round trip %q -> %q -> %q", value, guarded, got)
		}
	}
}

func TestValidateXLSXRowRejectsOverlongCell(t *testing.T) {
	if err := validateXLSXRow([]any{"ok", strings.Repeat("x", 32767)}); err != nil {
		t.Fatalf("32767 characters should be accepted: %v", err)
	}
	if err := validateXLSXRow([]any{strings.Repeat("x", 32768)}); err != errXLSXCellTooLarge {
		t.Fatalf("overlong cell error = %v", err)
	}
}

func TestAssetExportJobFilterRoundTrip(t *testing.T) {
	yes := true
	original := assetListQuery{
		typ: "ip", quality: db.AssetQualityOK, dsl: "(status:200)", taskID: 3,
		companyID: 9, sort: db.DefaultAssetSort(), priorityBand: "high",
		scored: &yes, tag: "prod", archived: &yes, freshness: "recent",
		relationKind: "cname", hasRelation: &yes,
	}
	got := assetExportJobFilterFromQuery(original).toAssetListQuery()
	if !reflect.DeepEqual(original, got) {
		t.Fatalf("round trip mismatch\nwant: %#v\n got: %#v", original, got)
	}
}

func TestPlaneExportCellsPreserveEveryAttrAndTopLevelFallback(t *testing.T) {
	item := db.AssetPlaneItem{
		RefID: 1, Kind: "host", Name: "host-1", Status: "active",
		AttrsRaw: json.RawMessage(`{
			"status":"attr-status",
			"custom":{"snowflake":900719925474099312345},
			"domain_controller_count":2
		}`),
	}
	cells, err := planeExportCells(item)
	if err != nil {
		t.Fatal(err)
	}
	if cells["status"] != "active" {
		t.Fatalf("top-level status was overwritten: %#v", cells["status"])
	}
	if cells["domain_controller_count"] != json.Number("2") {
		t.Fatalf("explicit attr column = %#v", cells["domain_controller_count"])
	}
	extra, ok := cells["attrs_extra_json"].(map[string]any)
	if !ok {
		t.Fatalf("attrs_extra_json = %#v", cells["attrs_extra_json"])
	}
	if extra["status"] != "attr-status" {
		t.Fatalf("same-named Attrs.status was lost: %#v", extra["status"])
	}
	custom, ok := extra["custom"].(map[string]any)
	if !ok || custom["snowflake"] != json.Number("900719925474099312345") {
		t.Fatalf("nested large number was not preserved: %#v", extra["custom"])
	}
}
