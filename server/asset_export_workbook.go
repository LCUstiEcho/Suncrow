package server

import (
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

const (
	assetWorkbookSummaryColumns = 4
	assetWorkbookHeaderHeight   = 30
	assetWorkbookRowHeight      = 20
)

type assetWorkbookTheme struct {
	Title     int
	Subtitle  int
	Section   int
	MetaLabel int
	MetaValue int
	Header    int
	Data      int
	DataAlt   int
	Total     int
}

type assetWorkbookMetaItem struct {
	Label string
	Value any
}

type assetWorkbookCountRow struct {
	Plane string
	Kind  string
	Sheet string
	Count int
}

func newAssetWorkbookTheme(f *excelize.File) (*assetWorkbookTheme, error) {
	cellBorder := []excelize.Border{
		{Type: "left", Color: "DBE4EE", Style: 1},
		{Type: "top", Color: "DBE4EE", Style: 1},
		{Type: "bottom", Color: "DBE4EE", Style: 1},
		{Type: "right", Color: "DBE4EE", Style: 1},
	}
	rowBorder := []excelize.Border{
		{Type: "bottom", Color: "DDE5EE", Style: 1},
	}
	headerBorder := []excelize.Border{
		{Type: "left", Color: "334155", Style: 1},
		{Type: "top", Color: "334155", Style: 1},
		{Type: "bottom", Color: "334155", Style: 1},
		{Type: "right", Color: "334155", Style: 1},
	}

	theme := &assetWorkbookTheme{}
	styles := []struct {
		target *int
		style  *excelize.Style
	}{
		{
			target: &theme.Title,
			style: &excelize.Style{
				Font: &excelize.Font{Bold: true, Color: "FFFFFF", Size: 18},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"0F172A"}},
				Alignment: &excelize.Alignment{
					Horizontal: "left", Vertical: "center", Indent: 1,
				},
			},
		},
		{
			target: &theme.Subtitle,
			style: &excelize.Style{
				Font: &excelize.Font{Color: "334155", Size: 10},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E2E8F0"}},
				Alignment: &excelize.Alignment{
					Horizontal: "left", Vertical: "center", Indent: 1,
				},
			},
		},
		{
			target: &theme.Section,
			style: &excelize.Style{
				Font: &excelize.Font{Bold: true, Color: "0E7490", Size: 11},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"CFFAFE"}},
				Alignment: &excelize.Alignment{
					Horizontal: "left", Vertical: "center", Indent: 1,
				},
			},
		},
		{
			target: &theme.MetaLabel,
			style: &excelize.Style{
				Font: &excelize.Font{Bold: true, Color: "475569", Size: 10},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F1F5F9"}},
				Alignment: &excelize.Alignment{
					Horizontal: "left", Vertical: "center", Indent: 1,
				},
				Border: cellBorder,
			},
		},
		{
			target: &theme.MetaValue,
			style: &excelize.Style{
				Font: &excelize.Font{Color: "0F172A", Size: 10},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFFFFF"}},
				Alignment: &excelize.Alignment{
					Horizontal: "left", Vertical: "center", Indent: 1,
				},
				Border: cellBorder,
			},
		},
		{
			target: &theme.Header,
			style: &excelize.Style{
				Font: &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
				Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1E293B"}},
				Alignment: &excelize.Alignment{
					Horizontal: "center", Vertical: "center", WrapText: true,
				},
				Border: headerBorder,
			},
		},
		{
			target: &theme.Data,
			style: &excelize.Style{
				Font:      &excelize.Font{Color: "334155", Size: 10},
				Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFFFFF"}},
				Alignment: &excelize.Alignment{Vertical: "center"},
				Border:    rowBorder,
			},
		},
		{
			target: &theme.DataAlt,
			style: &excelize.Style{
				Font:      &excelize.Font{Color: "334155", Size: 10},
				Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F8FAFC"}},
				Alignment: &excelize.Alignment{Vertical: "center"},
				Border:    rowBorder,
			},
		},
		{
			target: &theme.Total,
			style: &excelize.Style{
				Font:      &excelize.Font{Bold: true, Color: "0C4A6E", Size: 10},
				Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E0F2FE"}},
				Alignment: &excelize.Alignment{Vertical: "center"},
				Border: []excelize.Border{
					{Type: "top", Color: "94A3B8", Style: 1},
					{Type: "bottom", Color: "94A3B8", Style: 1},
				},
			},
		},
	}
	for _, item := range styles {
		id, err := f.NewStyle(item.style)
		if err != nil {
			return nil, err
		}
		*item.target = id
	}
	return theme, nil
}

func assetWorkbookColumnWidth(name string) float64 {
	key := strings.ToLower(strings.TrimSpace(name))
	switch key {
	case "id", "ref_id", "company_id", "owner_scope_id":
		return 12
	case "port":
		return 9
	case "status_code":
		return 11
	case "service_type", "service_name", "web_server", "cdn_name", "product":
		return 22
	case "domain", "root_domain", "fqdn":
		return 32
	case "hostname":
		return 26
	case "url":
		return 46
	case "path":
		return 36
	case "page_title":
		return 38
	case "technologies", "tech_stack":
		return 34
	case "summary":
		return 44
	case "name":
		return 34
	case "secondary":
		return 28
	case "scope":
		return 20
	case "source_ref":
		return 34
	case "ip", "ip_addresses", "mac_addresses":
		return 24
	case "jarm":
		return 24
	case "additional_json", "attrs_extra_json":
		return 46
	case "critical_roles", "roles", "roles_groups", "permissions_summary",
		"related_objects", "auth_services", "trust_partners", "domain_controllers",
		"services", "sources", "missing_fields", "tags", "verified_domains":
		return 30
	case "facet_a", "facet_b":
		return 24
	case "operating_system":
		return 24
	case "workgroup_name", "display_name", "upn":
		return 22
	case "sid", "domain_sid":
		return 26
	case "account_enabled", "is_admin":
		return 12
	case "protocol", "transport", "method", "join_state", "freshness", "status",
		"source_kind", "country_code", "cloud_environment", "sync_status",
		"consent_state", "join_type", "compliance_state":
		return 15
	case "screenshot_artifact_id", "task_source_node_id":
		return 16
	}
	switch {
	case strings.HasSuffix(key, "_id"):
		return 26
	case strings.HasSuffix(key, "_at"):
		return 22
	case strings.HasSuffix(key, "_count"):
		return 12
	case strings.HasSuffix(key, "_json"):
		return 44
	default:
		return 18
	}
}

func prepareAssetWorkbookDetailSheet(sw *excelize.StreamWriter, columns []assetExportColumn) error {
	for index, column := range columns {
		width := assetWorkbookColumnWidth(column.Key)
		if err := sw.SetColWidth(index+1, index+1, width); err != nil {
			return err
		}
	}
	return sw.SetPanes(&excelize.Panes{
		Freeze:      true,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})
}

func writeAssetWorkbookHeader(
	sw *excelize.StreamWriter,
	columns []assetExportColumn,
	theme *assetWorkbookTheme,
) error {
	row := make([]any, len(columns))
	for index, column := range columns {
		row[index] = column.Name
	}
	return sw.SetRow("A1", row, excelize.RowOpts{
		Height:  assetWorkbookHeaderHeight,
		StyleID: theme.Header,
	})
}

func writeAssetWorkbookDataRow(
	sw *excelize.StreamWriter,
	rowNumber int,
	row []any,
	theme *assetWorkbookTheme,
	index int,
) error {
	styleID := theme.Data
	if index%2 == 1 {
		styleID = theme.DataAlt
	}
	return sw.SetRow(fmt.Sprintf("A%d", rowNumber), row, excelize.RowOpts{
		Height:  assetWorkbookRowHeight,
		StyleID: styleID,
	})
}

func writeAssetWorkbookSummary(
	sw *excelize.StreamWriter,
	theme *assetWorkbookTheme,
	title, subtitle string,
	meta []assetWorkbookMetaItem,
	rows []assetWorkbookCountRow,
	total int,
) error {
	widths := []float64{20, 24, 32, 14}
	for index, width := range widths {
		if err := sw.SetColWidth(index+1, index+1, width); err != nil {
			return err
		}
	}
	merges := [][2]string{
		{"A1", "D1"},
		{"A2", "D2"},
		{"A4", "D4"},
	}
	for _, merge := range merges {
		if err := sw.MergeCell(merge[0], merge[1]); err != nil {
			return err
		}
	}

	styledRow := func(styleID int, values ...any) []any {
		out := make([]any, assetWorkbookSummaryColumns)
		for index := range out {
			var value any
			if index < len(values) {
				value = values[index]
			}
			out[index] = excelize.Cell{Value: value, StyleID: styleID}
		}
		return out
	}

	if err := sw.SetRow("A1", styledRow(theme.Title, title), excelize.RowOpts{Height: 32}); err != nil {
		return err
	}
	if err := sw.SetRow("A2", styledRow(theme.Subtitle, subtitle), excelize.RowOpts{Height: 22}); err != nil {
		return err
	}
	if err := sw.SetRow("A4", styledRow(theme.Section, "Export details"), excelize.RowOpts{Height: 22}); err != nil {
		return err
	}

	rowNumber := 5
	for _, item := range meta {
		start := fmt.Sprintf("B%d", rowNumber)
		end := fmt.Sprintf("D%d", rowNumber)
		if err := sw.MergeCell(start, end); err != nil {
			return err
		}
		if err := sw.SetRow(
			fmt.Sprintf("A%d", rowNumber),
			[]any{
				excelize.Cell{Value: item.Label, StyleID: theme.MetaLabel},
				excelize.Cell{Value: item.Value, StyleID: theme.MetaValue},
				excelize.Cell{StyleID: theme.MetaValue},
				excelize.Cell{StyleID: theme.MetaValue},
			},
			excelize.RowOpts{Height: 20},
		); err != nil {
			return err
		}
		rowNumber++
	}

	rowNumber++
	if err := sw.SetRow(
		fmt.Sprintf("A%d", rowNumber),
		styledRow(theme.Header, "Plane", "Asset type", "Sheet", "Assets"),
		excelize.RowOpts{Height: assetWorkbookHeaderHeight},
	); err != nil {
		return err
	}
	rowNumber++
	for index, item := range rows {
		styleID := theme.Data
		if index%2 == 1 {
			styleID = theme.DataAlt
		}
		if err := sw.SetRow(
			fmt.Sprintf("A%d", rowNumber),
			[]any{
				excelize.Cell{Value: item.Plane, StyleID: styleID},
				excelize.Cell{Value: item.Kind, StyleID: styleID},
				excelize.Cell{Value: item.Sheet, StyleID: styleID},
				excelize.Cell{Value: item.Count, StyleID: styleID},
			},
			excelize.RowOpts{Height: assetWorkbookRowHeight},
		); err != nil {
			return err
		}
		rowNumber++
	}

	if err := sw.MergeCell(
		fmt.Sprintf("A%d", rowNumber),
		fmt.Sprintf("C%d", rowNumber),
	); err != nil {
		return err
	}
	if err := sw.SetRow(
		fmt.Sprintf("A%d", rowNumber),
		styledRow(theme.Total, "Total", "", "", total),
		excelize.RowOpts{Height: 24},
	); err != nil {
		return err
	}
	return nil
}

func assetWorkbookTabColor(plane, kind string) string {
	switch plane {
	case "external":
		switch kind {
		case "root_domain":
			return "2563EB"
		case "ip":
			return "0EA5E9"
		case "subdomain":
			return "06B6D4"
		case "app":
			return "14B8A6"
		case "service":
			return "22C55E"
		case "endpoint":
			return "84CC16"
		default:
			return "0284C7"
		}
	case "intranet":
		switch kind {
		case "host":
			return "F59E0B"
		case "ad_domain":
			return "D97706"
		case "identity":
			return "EF4444"
		case "service":
			return "F97316"
		case "app":
			return "E11D48"
		case "endpoint":
			return "C2410C"
		default:
			return "EA580C"
		}
	case "cloud":
		switch kind {
		case "aad_tenant":
			return "8B5CF6"
		case "identity_principal":
			return "A855F7"
		case "app_sp":
			return "6366F1"
		case "device":
			return "EC4899"
		default:
			return "9333EA"
		}
	default:
		return "0F172A"
	}
}

func finishAssetWorkbookSheet(f *excelize.File, sheet, plane, kind string) error {
	tabColor := assetWorkbookTabColor(plane, kind)
	if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{TabColorRGB: &tabColor}); err != nil {
		return err
	}
	showGridLines := false
	zoom := 90.0
	return f.SetSheetView(sheet, 0, &excelize.ViewOptions{
		ShowGridLines: &showGridLines,
		ZoomScale:     &zoom,
	})
}
