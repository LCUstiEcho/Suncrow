package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

var errXLSXCellTooLarge = errors.New("a structured export value exceeds Excel's 32767-character cell limit; export CSV or JSON instead")

func planeExportScopeName(scope db.AssetOwnerScope) string {
	value := strings.TrimSpace(scope.Value)
	if value == "" && scope.CompanyID != nil {
		value = "company-" + fmt.Sprint(*scope.CompanyID)
	}
	value = strings.ReplaceAll(value, ":", "-")
	if value == "" {
		value = "all"
	}
	return value
}

func planeExportFilename(plane string, scope db.AssetOwnerScope, kind, ext string, now time.Time) string {
	name := "suncrow-" + plane + "-assets-"
	if companyName := exportFilenameSegment(scope.CompanyName); companyName != "" {
		name += companyName
	} else {
		name += planeExportScopeName(scope)
	}
	if kind != "" {
		name += "-" + kind
	}
	return name + "-" + now.UTC().Format("20060102-150405") + "." + ext
}

func validateXLSXRow(row []any) error {
	for _, cell := range row {
		if value, ok := cell.(string); ok && len([]rune(value)) > 32767 {
			return errXLSXCellTooLarge
		}
	}
	return nil
}

func (s *Server) planeExportTotals(ctx context.Context, store *db.AssetPlaneStore, filter db.AssetPlaneFilter, kinds []string) (map[string]int, int, error) {
	totals := make(map[string]int, len(kinds))
	grand := 0
	for _, kind := range kinds {
		current := filter
		current.Type = kind
		exp, err := store.BeginAssetPlaneExportContext(ctx, current, assetExportPageSize)
		if err != nil {
			return nil, 0, err
		}
		totals[kind] = exp.Total()
		grand += exp.Total()
		_ = exp.Close()
	}
	return totals, grand, nil
}

func (s *Server) writePlaneCSVRows(
	ctx context.Context,
	store *db.AssetPlaneStore,
	filter db.AssetPlaneFilter,
	kind string,
	writer *csv.Writer,
	remaining int,
	progress exportProgressFunc,
	doneBase, grandTotal int,
) (int, error) {
	columns := planeExportColumns()
	if err := writeCSVHeader(writer, columns); err != nil {
		return 0, err
	}
	current := filter
	current.Type = kind
	exp, err := store.BeginAssetPlaneExportContext(ctx, current, assetExportPageSize)
	if err != nil {
		return 0, err
	}
	defer exp.Close()
	written := 0
	for written < remaining {
		page, err := exp.NextPage()
		if err != nil {
			return written, err
		}
		if len(page) == 0 {
			break
		}
		for _, item := range page {
			if written >= remaining {
				break
			}
			cells, err := planeExportCells(item)
			if err != nil {
				return written, err
			}
			if err := writer.Write(planeCSVRow(cells, columns)); err != nil {
				return written, err
			}
			written++
		}
		if err := progress(doneBase+written, grandTotal); err != nil {
			return written, err
		}
	}
	writer.Flush()
	return written, writer.Error()
}

func (s *Server) buildAssetPlaneExport(
	ctx context.Context,
	store *db.AssetPlaneStore,
	filter db.AssetPlaneFilter,
	format string,
	progress exportProgressFunc,
) (data []byte, filename, contentType string, meta exportBuildMeta, err error) {
	if store == nil {
		return nil, "", "", meta, fmt.Errorf("database unavailable")
	}
	if progress == nil {
		progress = noopExportProgress
	}
	kind, err := db.NormalizeAssetPlaneKind(filter.Plane, filter.Type)
	if err != nil {
		return nil, "", "", meta, err
	}
	kinds := db.AssetPlaneKinds(filter.Plane)
	if kind != "" {
		kinds = []string{kind}
	}
	totals, grandTotal, err := s.planeExportTotals(ctx, store, filter, kinds)
	if err != nil {
		return nil, "", "", meta, err
	}
	meta.FieldSchema = assetExportFieldSchema
	meta.TotalCount = grandTotal
	meta.Planes = map[string]int{}
	now := time.Now().UTC()
	switch format {
	case "csv":
		if kind != "" {
			var buf bytes.Buffer
			_, _ = buf.Write([]byte{0xEF, 0xBB, 0xBF})
			cw := csv.NewWriter(&buf)
			written, err := s.writePlaneCSVRows(ctx, store, filter, kind, cw, assetExportMaxRows, progress, 0, grandTotal)
			if err != nil {
				return nil, "", "", meta, err
			}
			meta.ExportedCount = written
			meta.Planes[filter.Plane] = written
			meta.Truncated = grandTotal > written
			return buf.Bytes(), planeExportFilename(filter.Plane, filter.Owner, kind, "csv", now), "text/csv; charset=utf-8", meta, nil
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		writtenAll := 0
		for _, currentKind := range kinds {
			entry, err := zw.Create("assets-" + filter.Plane + "-" + currentKind + ".csv")
			if err != nil {
				return nil, "", "", meta, err
			}
			_, _ = entry.Write([]byte{0xEF, 0xBB, 0xBF})
			remaining := assetExportMaxRows - writtenAll
			if remaining < 0 {
				remaining = 0
			}
			written, err := s.writePlaneCSVRows(ctx, store, filter, currentKind, csv.NewWriter(entry), remaining, progress, writtenAll, grandTotal)
			if err != nil {
				return nil, "", "", meta, err
			}
			writtenAll += written
		}
		if err := zw.Close(); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = writtenAll
		meta.Planes[filter.Plane] = writtenAll
		meta.Truncated = grandTotal > writtenAll
		return buf.Bytes(), planeExportFilename(filter.Plane, filter.Owner, "", "zip", now), "application/zip", meta, nil
	case "json":
		var buf bytes.Buffer
		_ = buf.WriteByte('[')
		written := 0
		for _, currentKind := range kinds {
			current := filter
			current.Type = currentKind
			exp, err := store.BeginAssetPlaneExportContext(ctx, current, assetExportPageSize)
			if err != nil {
				return nil, "", "", meta, err
			}
			for written < assetExportMaxRows {
				page, err := exp.NextPage()
				if err != nil {
					_ = exp.Close()
					return nil, "", "", meta, err
				}
				if len(page) == 0 {
					break
				}
				for _, item := range page {
					if written >= assetExportMaxRows {
						break
					}
					record, err := planeExportCells(item)
					if err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					raw, err := json.Marshal(record)
					if err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					if written > 0 {
						_ = buf.WriteByte(',')
					}
					_, _ = buf.Write(raw)
					written++
				}
				if err := progress(written, grandTotal); err != nil {
					_ = exp.Close()
					return nil, "", "", meta, err
				}
			}
			_ = exp.Close()
		}
		_ = buf.WriteByte(']')
		meta.ExportedCount = written
		meta.Planes[filter.Plane] = written
		meta.Truncated = grandTotal > written
		return buf.Bytes(), planeExportFilename(filter.Plane, filter.Owner, kind, "json", now), "application/json; charset=utf-8", meta, nil
	case "xlsx":
		f := excelize.NewFile()
		defer f.Close()
		theme, err := newAssetWorkbookTheme(f)
		if err != nil {
			return nil, "", "", meta, err
		}
		_ = f.SetSheetName("Sheet1", "Summary")
		if err := finishAssetWorkbookSheet(f, "Summary", "", ""); err != nil {
			return nil, "", "", meta, err
		}
		summary, _ := f.NewStreamWriter("Summary")
		summaryRows := make([]assetWorkbookCountRow, 0, len(kinds))
		for _, currentKind := range kinds {
			summaryRows = append(summaryRows, assetWorkbookCountRow{
				Plane: filter.Plane, Kind: currentKind, Sheet: currentKind, Count: totals[currentKind],
			})
		}
		metaRows := []assetWorkbookMetaItem{
			{Label: "Plane", Value: filter.Plane},
		}
		if filter.Owner.CompanyName != "" {
			metaRows = append(metaRows, assetWorkbookMetaItem{Label: "Company", Value: filter.Owner.CompanyName})
		}
		metaRows = append(metaRows,
			assetWorkbookMetaItem{Label: "Owner scope", Value: planeExportScopeName(filter.Owner)},
			assetWorkbookMetaItem{Label: "Field schema", Value: assetExportFieldSchema},
			assetWorkbookMetaItem{Label: "Exported at", Value: now.Format(time.RFC3339)},
			assetWorkbookMetaItem{Label: "Total assets", Value: grandTotal},
		)
		if err := writeAssetWorkbookSummary(
			summary,
			theme,
			"Suncrow Asset Export",
			filter.Plane+" assets · "+now.Format("2006-01-02 15:04 UTC"),
			metaRows,
			summaryRows,
			grandTotal,
		); err != nil {
			return nil, "", "", meta, err
		}
		if err := summary.Flush(); err != nil {
			return nil, "", "", meta, err
		}
		columns := planeExportColumns()
		written := 0
		for _, currentKind := range kinds {
			if _, err := f.NewSheet(currentKind); err != nil {
				return nil, "", "", meta, err
			}
			if err := finishAssetWorkbookSheet(f, currentKind, filter.Plane, currentKind); err != nil {
				return nil, "", "", meta, err
			}
			sw, err := f.NewStreamWriter(currentKind)
			if err != nil {
				return nil, "", "", meta, err
			}
			if err := prepareAssetWorkbookDetailSheet(sw, columns); err != nil {
				return nil, "", "", meta, err
			}
			if err := writeAssetWorkbookHeader(sw, columns, theme); err != nil {
				return nil, "", "", meta, err
			}
			current := filter
			current.Type = currentKind
			exp, err := store.BeginAssetPlaneExportContext(ctx, current, assetExportPageSize)
			if err != nil {
				return nil, "", "", meta, err
			}
			rowNumber := 2
			rowIndex := 0
			for written < assetExportXLSXMaxRows {
				page, err := exp.NextPage()
				if err != nil {
					_ = exp.Close()
					return nil, "", "", meta, err
				}
				if len(page) == 0 {
					break
				}
				for _, item := range page {
					if written >= assetExportXLSXMaxRows {
						break
					}
					cells, err := planeExportCells(item)
					if err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					row := planeXLSXRow(cells, columns)
					if err := validateXLSXRow(row); err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					if err := writeAssetWorkbookDataRow(sw, rowNumber, row, theme, rowIndex); err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					rowNumber++
					rowIndex++
					written++
				}
				if err := progress(written, grandTotal); err != nil {
					_ = exp.Close()
					return nil, "", "", meta, err
				}
			}
			_ = exp.Close()
			if err := sw.Flush(); err != nil {
				return nil, "", "", meta, err
			}
			lastCol, _ := excelize.ColumnNumberToName(len(columns))
			end := rowNumber - 1
			if end < 1 {
				end = 1
			}
			_ = f.AutoFilter(currentKind, fmt.Sprintf("A1:%s%d", lastCol, end), nil)
		}
		var buf bytes.Buffer
		if err := f.Write(&buf); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = written
		meta.Planes[filter.Plane] = written
		meta.Truncated = grandTotal > written
		return buf.Bytes(), planeExportFilename(filter.Plane, filter.Owner, kind, "xlsx", now), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", meta, nil
	default:
		return nil, "", "", meta, fmt.Errorf("unsupported export format %q", format)
	}
}
