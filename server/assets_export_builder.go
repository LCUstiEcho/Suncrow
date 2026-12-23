package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

func noopExportProgress(_ int, _ int) error { return nil }

func assetExportScopeName(aq assetListQuery) string {
	if aq.companyID > 0 {
		return "company-" + strconv.FormatInt(aq.companyID, 10)
	}
	if aq.unassigned {
		return "unassigned"
	}
	return "all"
}

func assetExportFilename(aq assetListQuery, typ, ext string, now time.Time) string {
	name := "suncrow-assets-" + assetExportScopeName(aq)
	if typ != "" {
		name += "-" + typ
	}
	return name + "-" + now.UTC().Format("20060102-150405") + "." + ext
}

func externalCSVHeader() []string {
	out := make([]string, len(externalAssetExportColumnsV2))
	for i, column := range externalAssetExportColumnsV2 {
		out[i] = column.Name
	}
	return out
}

func externalXLSXHeader(styleID int) []any {
	out := make([]any, len(externalAssetExportColumnsV2))
	for i, column := range externalAssetExportColumnsV2 {
		out[i] = excelize.Cell{Value: column.Name, StyleID: styleID}
	}
	return out
}

func (s *Server) writeExternalAssetsCSV(
	ctx context.Context,
	writer *csv.Writer,
	as *db.AssetStore,
	aq assetListQuery,
	limit int,
	progress exportProgressFunc,
	onWrite func(int64),
) (total int, written int, err error) {
	if err := writer.Write(externalCSVHeader()); err != nil {
		return 0, 0, err
	}
	page, total, err := queryAssetList(as, aq, assetExportPageSize, 0)
	if err != nil {
		return 0, 0, err
	}
	for offset := 0; written < limit; offset += assetExportPageSize {
		if len(page) == 0 {
			break
		}
		if err := as.AttachExportOwnership(ctx, page); err != nil {
			return total, written, err
		}
		for _, asset := range page {
			if written >= limit {
				break
			}
			record, err := externalAssetExportRecord(asset)
			if err != nil {
				return total, written, err
			}
			if err := writer.Write(externalCSVRow(record)); err != nil {
				return total, written, err
			}
			written++
			if onWrite != nil {
				onWrite(1)
			}
		}
		if written >= limit || offset+assetExportPageSize >= total {
			break
		}
		if err := progress(written, total); err != nil {
			return total, written, err
		}
		page, _, err = queryAssetList(as, aq, assetExportPageSize, offset+assetExportPageSize)
		if err != nil {
			return total, written, err
		}
	}
	writer.Flush()
	return total, written, writer.Error()
}

func (s *Server) buildAssetsExport(
	ctx context.Context,
	aq assetListQuery,
	format, typesRaw string,
	progress exportProgressFunc,
) (data []byte, filename, contentType string, meta exportBuildMeta, err error) {
	as := s.assetStore()
	if as == nil {
		return nil, "", "", meta, fmt.Errorf("database unavailable")
	}
	if progress == nil {
		progress = noopExportProgress
	}
	now := time.Now().UTC()
	meta.FieldSchema = assetExportFieldSchema
	switch format {
	case "csv":
		multi := aq.typ == "" && (aq.companyID > 0 || aq.unassigned || aq.quality != "" || aq.dsl != "" || aq.taskID > 0 || strings.TrimSpace(typesRaw) != "")
		if !multi {
			if aq.typ == "" {
				aq.typ = "root_domain"
			}
			var buf bytes.Buffer
			_, _ = buf.Write([]byte{0xEF, 0xBB, 0xBF})
			writer := csv.NewWriter(&buf)
			total, written, err := s.writeExternalAssetsCSV(ctx, writer, as, aq, assetExportMaxRows, progress, nil)
			if err != nil {
				return nil, "", "", meta, err
			}
			meta.TotalCount, meta.ExportedCount = total, written
			meta.Truncated = total > written
			return buf.Bytes(), assetExportFilename(aq, aq.typ, "csv", now), "text/csv; charset=utf-8", meta, nil
		}
		sheets, err := selectedAssetXLSXSheets(typesRaw)
		if err != nil {
			return nil, "", "", meta, err
		}
		totals := make([]int, len(sheets))
		for i, sheet := range sheets {
			query := aq
			query.typ = sheet.Type
			_, totals[i], err = queryAssetList(as, query, 1, 0)
			if err != nil {
				return nil, "", "", meta, err
			}
			meta.TotalCount += totals[i]
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		writtenAll := 0
		for _, sheet := range sheets {
			entry, err := zw.Create("assets-external-" + sheet.Type + ".csv")
			if err != nil {
				return nil, "", "", meta, err
			}
			_, _ = entry.Write([]byte{0xEF, 0xBB, 0xBF})
			cw := csv.NewWriter(entry)
			query := aq
			query.typ = sheet.Type
			writtenThis := 0
			remaining := assetExportMaxRows - writtenAll
			_, count, err := s.writeExternalAssetsCSV(ctx, cw, as, query, remaining, func(done, total int) error {
				return progress(writtenAll+done, meta.TotalCount)
			}, func(n int64) { writtenThis += int(n) })
			if err != nil {
				return nil, "", "", meta, err
			}
			writtenAll += writtenThis
			if writtenAll >= assetExportMaxRows {
				remaining = 0
			}
			_ = count
		}
		if err := zw.Close(); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = writtenAll
		meta.Truncated = meta.TotalCount > writtenAll
		return buf.Bytes(), assetExportFilename(aq, "", "zip", now), "application/zip", meta, nil
	case "json":
		if aq.typ == "" && aq.companyID == 0 && !aq.unassigned && aq.quality == "" && aq.dsl == "" && aq.taskID == 0 {
			aq.typ = "root_domain"
		}
		var buf bytes.Buffer
		_, _ = buf.WriteString("[")
		page, total, err := queryAssetList(as, aq, assetExportPageSize, 0)
		if err != nil {
			return nil, "", "", meta, err
		}
		written := 0
		for offset := 0; written < assetExportMaxRows; offset += assetExportPageSize {
			if len(page) == 0 {
				break
			}
			if err := as.AttachExportOwnership(ctx, page); err != nil {
				return nil, "", "", meta, err
			}
			for _, asset := range page {
				if written >= assetExportMaxRows {
					break
				}
				record, err := externalAssetExportRecord(asset)
				if err != nil {
					return nil, "", "", meta, err
				}
				raw, err := json.Marshal(record)
				if err != nil {
					return nil, "", "", meta, err
				}
				if written > 0 {
					_ = buf.WriteByte(',')
				}
				_, _ = buf.Write(raw)
				written++
			}
			if written >= assetExportMaxRows || offset+assetExportPageSize >= total {
				break
			}
			if err := progress(written, total); err != nil {
				return nil, "", "", meta, err
			}
			page, _, err = queryAssetList(as, aq, assetExportPageSize, offset+assetExportPageSize)
			if err != nil {
				return nil, "", "", meta, err
			}
		}
		_ = buf.WriteByte(']')
		meta.TotalCount, meta.ExportedCount = total, written
		meta.Truncated = total > written
		return buf.Bytes(), assetExportFilename(aq, aq.typ, "json", now), "application/json; charset=utf-8", meta, nil
	case "xlsx":
		var sheets []assetXLSXSheet
		companyName := ""
		if aq.companyID > 0 {
			company, err := s.companyStore().GetCompany(aq.companyID)
			if err != nil {
				return nil, "", "", meta, err
			}
			if company == nil {
				return nil, "", "", meta, fmt.Errorf("company not found")
			}
			companyName = company.Name
		}
		switch {
		case aq.typ != "":
			sheets = []assetXLSXSheet{{Type: aq.typ, Sheet: assetXLSXSheetName(aq.typ)}}
		case aq.companyID > 0:
			sheets, err = selectedAssetXLSXSheets(typesRaw)
			if err != nil {
				return nil, "", "", meta, err
			}
		default:
			return nil, "", "", meta, fmt.Errorf("company_id or type is required for xlsx export")
		}
		f := excelize.NewFile()
		defer f.Close()
		headerStyle, _ := f.NewStyle(&excelize.Style{
			Font: &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
			Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F2937"}},
		})
		labelStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
		_ = f.SetSheetName("Sheet1", "Summary")
		summary, _ := f.NewStreamWriter("Summary")
		_ = summary.SetRow("A1", []any{"Suncrow asset export"})
		summaryRow := 2
		if aq.companyID > 0 {
			_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{excelize.Cell{Value: "Company", StyleID: labelStyle}, companyName})
			summaryRow++
		}
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{excelize.Cell{Value: "Field schema", StyleID: labelStyle}, assetExportFieldSchema})
		summaryRow++
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{excelize.Cell{Value: "Scope", StyleID: labelStyle}, assetExportScopeName(aq)})
		summaryRow += 2
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{
			excelize.Cell{Value: "Asset type", StyleID: headerStyle},
			excelize.Cell{Value: "Sheet", StyleID: headerStyle},
			excelize.Cell{Value: "Assets", StyleID: headerStyle},
		})
		summaryRow++
		written := 0
		for _, sheet := range sheets {
			query := aq
			query.typ = sheet.Type
			page, total, err := queryAssetList(as, query, assetExportPageSize, 0)
			if err != nil {
				return nil, "", "", meta, err
			}
			meta.TotalCount += total
			_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{sheet.Type, sheet.Sheet, total})
			summaryRow++
			if _, err := f.NewSheet(sheet.Sheet); err != nil {
				return nil, "", "", meta, err
			}
			sw, err := f.NewStreamWriter(sheet.Sheet)
			if err != nil {
				return nil, "", "", meta, err
			}
			if err := sw.SetRow("A1", externalXLSXHeader(headerStyle)); err != nil {
				return nil, "", "", meta, err
			}
			rowNumber := 2
			for offset := 0; written < assetExportXLSXMaxRows; offset += assetExportPageSize {
				if len(page) == 0 {
					break
				}
				if err := as.AttachExportOwnership(ctx, page); err != nil {
					return nil, "", "", meta, err
				}
				for _, asset := range page {
					if written >= assetExportXLSXMaxRows {
						break
					}
					record, err := externalAssetExportRecord(asset)
					if err != nil {
						return nil, "", "", meta, err
					}
					if err := sw.SetRow(fmt.Sprintf("A%d", rowNumber), externalXLSXRow(record)); err != nil {
						return nil, "", "", meta, err
					}
					rowNumber++
					written++
				}
				if written >= assetExportXLSXMaxRows || offset+assetExportPageSize >= total {
					break
				}
				if err := progress(written, meta.TotalCount); err != nil {
					return nil, "", "", meta, err
				}
				page, _, err = queryAssetList(as, query, assetExportPageSize, offset+assetExportPageSize)
				if err != nil {
					return nil, "", "", meta, err
				}
			}
			_ = sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
			if err := sw.Flush(); err != nil {
				return nil, "", "", meta, err
			}
			lastCol, _ := excelize.ColumnNumberToName(len(externalAssetExportColumnsV2))
			end := rowNumber - 1
			if end < 1 {
				end = 1
			}
			_ = f.AutoFilter(sheet.Sheet, fmt.Sprintf("A1:%s%d", lastCol, end), nil)
		}
		if err := summary.Flush(); err != nil {
			return nil, "", "", meta, err
		}
		var buf bytes.Buffer
		if err := f.Write(&buf); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = written
		meta.Truncated = meta.TotalCount > written
		return buf.Bytes(), assetExportFilename(aq, aq.typ, "xlsx", now), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", meta, nil
	default:
		return nil, "", "", meta, fmt.Errorf("unsupported export format %q", format)
	}
}
