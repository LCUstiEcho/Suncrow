package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

const assetExportXLSXMaxRows = 100000

type assetXLSXSheet struct {
	Type  string
	Sheet string
}

var assetXLSXSheets = []assetXLSXSheet{
	{Type: "root_domain", Sheet: "Root domains"},
	{Type: "ip", Sheet: "IP"},
	{Type: "subdomain", Sheet: "Subdomains"},
	{Type: "app", Sheet: "Apps"},
	{Type: "service", Sheet: "Services"},
	{Type: "endpoint", Sheet: "Endpoints"},
}

func assetXLSXSheetName(typ string) string {
	for _, sheet := range assetXLSXSheets {
		if sheet.Type == typ {
			return sheet.Sheet
		}
	}
	return "Assets"
}

func selectedAssetXLSXSheets(raw string) ([]assetXLSXSheet, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return assetXLSXSheets, nil
	}
	wanted := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		typ := strings.TrimSpace(part)
		if typ == "" {
			continue
		}
		if !isKnownAssetXLSXType(typ) {
			return nil, fmt.Errorf("unknown asset type %q", typ)
		}
		wanted[typ] = true
	}
	if len(wanted) == 0 {
		return nil, fmt.Errorf("select at least one asset type")
	}
	selected := make([]assetXLSXSheet, 0, len(wanted))
	for _, sheet := range assetXLSXSheets {
		if wanted[sheet.Type] {
			selected = append(selected, sheet)
		}
	}
	return selected, nil
}

func isKnownAssetXLSXType(typ string) bool {
	for _, sheet := range assetXLSXSheets {
		if sheet.Type == typ {
			return true
		}
	}
	return false
}

func assetXLSXRow(a *db.Asset) []interface{} {
	values := assetCSVRow(a)
	out := make([]interface{}, len(values))
	for i, value := range values {
		out[i] = value
	}
	out[0] = a.ID
	if a.CompanyID != nil {
		out[2] = *a.CompanyID
	} else {
		out[2] = nil
	}
	if a.Port != nil {
		out[6] = *a.Port
	} else {
		out[6] = nil
	}
	if a.StatusCode != nil {
		out[10] = *a.StatusCode
	} else {
		out[10] = nil
	}
	if a.ScreenshotArtifactID != nil {
		out[19] = *a.ScreenshotArtifactID
	} else {
		out[19] = nil
	}
	return out
}

func assetXLSXHeaderCells(styleID int) []interface{} {
	cells := make([]interface{}, len(assetExportColumns))
	for i, column := range assetExportColumns {
		cells[i] = excelize.Cell{Value: column, StyleID: styleID}
	}
	return cells
}

// exportAssetsXLSX writes one workbook. A company-scoped request produces one
// sheet per selected asset type plus a summary sheet; a single-type request
// produces one asset sheet.
func (s *Server) exportAssetsXLSX(w http.ResponseWriter, r *http.Request, as *db.AssetStore, aq assetListQuery) {
	var sheets []assetXLSXSheet
	switch {
	case aq.typ != "":
		sheets = []assetXLSXSheet{{Type: aq.typ, Sheet: assetXLSXSheetName(aq.typ)}}
	case aq.companyID > 0:
		selected, err := selectedAssetXLSXSheets(r.URL.Query().Get("types"))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		sheets = selected
	default:
		writeErr(w, http.StatusBadRequest, "company_id or type is required for xlsx export")
		return
	}

	companyName := ""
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
		companyName = company.Name
	}

	type sheetData struct {
		spec  assetXLSXSheet
		first []*db.Asset
		total int
	}
	data := make([]sheetData, 0, len(sheets))
	grandTotal := 0
	for _, spec := range sheets {
		query := aq
		query.typ = spec.Type
		first, total, err := queryAssetList(as, query, assetExportPageSize, 0)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		data = append(data, sheetData{spec: spec, first: first, total: total})
		grandTotal += total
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
	_ = summary.SetRow("A1", []interface{}{excelize.Cell{Value: "Suncrow asset export", StyleID: titleStyle}})
	_ = summary.SetRow("A2", []interface{}{excelize.Cell{Value: "Company", StyleID: labelStyle}, companyName})
	_ = summary.SetRow("A3", []interface{}{excelize.Cell{Value: "Company ID", StyleID: labelStyle}, aq.companyID})
	_ = summary.SetRow("A4", []interface{}{
		excelize.Cell{Value: "Exported at", StyleID: labelStyle},
		time.Now().UTC().Format(time.RFC3339),
	})
	_ = summary.SetRow("A5", []interface{}{excelize.Cell{Value: "Total assets", StyleID: labelStyle}, grandTotal})
	_ = summary.SetRow("A7", []interface{}{
		excelize.Cell{Value: "Asset type", StyleID: headerStyle},
		excelize.Cell{Value: "Sheet", StyleID: headerStyle},
		excelize.Cell{Value: "Assets", StyleID: headerStyle},
	})
	summaryRow := 8
	for _, item := range data {
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []interface{}{item.spec.Sheet, item.spec.Sheet, item.total})
		summaryRow++
	}
	_ = summary.SetColWidth(1, 2, 22)
	_ = summary.SetColWidth(3, 3, 12)
	if err := summary.Flush(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	written := 0
	for _, item := range data {
		if _, err := f.NewSheet(item.spec.Sheet); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sw, err := f.NewStreamWriter(item.spec.Sheet)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := sw.SetRow("A1", assetXLSXHeaderCells(headerStyle)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		rowNumber := 2
		page := item.first
		for offset := 0; written < assetExportXLSXMaxRows; offset += assetExportPageSize {
			for _, asset := range page {
				if written >= assetExportXLSXMaxRows {
					break
				}
				if err := sw.SetRow(fmt.Sprintf("A%d", rowNumber), assetXLSXRow(asset)); err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				rowNumber++
				written++
			}
			if written >= assetExportXLSXMaxRows || len(page) < assetExportPageSize || offset+assetExportPageSize >= item.total {
				break
			}
			query := aq
			query.typ = item.spec.Type
			page, _, err = queryAssetList(as, query, assetExportPageSize, offset+assetExportPageSize)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}

		_ = sw.SetColWidth(1, 3, 12)
		_ = sw.SetColWidth(4, 5, 28)
		_ = sw.SetColWidth(6, 6, 18)
		_ = sw.SetColWidth(7, 7, 8)
		_ = sw.SetColWidth(8, 8, 42)
		_ = sw.SetColWidth(9, 10, 20)
		_ = sw.SetColWidth(11, 11, 10)
		_ = sw.SetColWidth(12, 12, 36)
		_ = sw.SetColWidth(13, 13, 28)
		_ = sw.SetColWidth(14, 16, 18)
		_ = sw.SetColWidth(17, 17, 10)
		_ = sw.SetColWidth(18, 19, 18)
		_ = sw.SetColWidth(20, 20, 14)
		_ = sw.SetColWidth(21, 22, 20)
		_ = sw.SetPanes(&excelize.Panes{
			Freeze:      true,
			YSplit:      1,
			TopLeftCell: "A2",
			ActivePane:  "bottomLeft",
		})
		if err := sw.Flush(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		filterEnd := rowNumber - 1
		if filterEnd < 1 {
			filterEnd = 1
		}
		_ = f.AutoFilter(item.spec.Sheet, fmt.Sprintf("A1:V%d", filterEnd), nil)
	}

	name := "suncrow-assets"
	if aq.companyID > 0 {
		name += "-company-" + strconv.FormatInt(aq.companyID, 10)
	} else {
		name += "-" + aq.typ
	}
	name += "-" + time.Now().UTC().Format("20060102-150405") + ".xlsx"
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	if truncated {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	if err := f.Write(w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
