package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

func companyAssetsExportFilenameV2(companyID int64, ext string, now time.Time) string {
	return "suncrow-company-" + strconv.FormatInt(companyID, 10) + "-assets-" +
		now.UTC().Format("20060102-150405") + "." + ext
}

func (s *Server) companyExportContext(companyID int64) (db.AssetOwnerScope, bool, error) {
	store := s.assetPlaneStore()
	if store == nil {
		return db.AssetOwnerScope{}, false, fmt.Errorf("database unavailable")
	}
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
		return db.AssetOwnerScope{}, false, nil
	}
	if err != nil {
		return db.AssetOwnerScope{}, false, err
	}
	return scope, true, nil
}

func (s *Server) writeExternalCompanyCSV(
	ctx context.Context,
	writer *csv.Writer,
	as *db.AssetStore,
	companyID int64,
	remaining int,
	progress exportProgressFunc,
	doneBase, grandTotal int,
) (int, error) {
	query := assetListQuery{companyID: companyID, sort: db.DefaultAssetSort()}
	_, written, err := s.writeExternalAssetsCSV(ctx, writer, as, query, remaining, func(done, _ int) error {
		return progress(doneBase+done, grandTotal)
	}, nil)
	return written, err
}

func (s *Server) buildCompanyAssetsExport(
	ctx context.Context,
	companyID int64,
	format string,
	progress exportProgressFunc,
) (data []byte, filename, contentType string, meta exportBuildMeta, err error) {
	as := s.assetStore()
	planes := s.assetPlaneStore()
	companies := s.companyStore()
	if as == nil || planes == nil || companies == nil {
		return nil, "", "", meta, fmt.Errorf("database unavailable")
	}
	company, err := companies.GetCompany(companyID)
	if err != nil {
		return nil, "", "", meta, err
	}
	if company == nil {
		return nil, "", "", meta, fmt.Errorf("company not found")
	}
	scope, hasScope, err := s.companyExportContext(companyID)
	if err != nil {
		return nil, "", "", meta, err
	}
	if progress == nil {
		progress = noopExportProgress
	}
	externalTotal, err := as.CountByCompany(companyID, "", db.AssetListFilter{})
	if err != nil {
		return nil, "", "", meta, err
	}
	planeTotals := map[string]int{}
	grandTotal := externalTotal
	if hasScope {
		for _, plane := range []string{db.AssetPlaneIntranet, db.AssetPlaneCloud} {
			exp, err := planes.BeginAssetPlaneExportContext(ctx, db.AssetPlaneFilter{Plane: plane, Owner: scope}, assetExportPageSize)
			if err != nil {
				return nil, "", "", meta, err
			}
			planeTotals[plane] = exp.Total()
			grandTotal += exp.Total()
			_ = exp.Close()
		}
	}
	meta.FieldSchema = assetExportFieldSchema
	meta.TotalCount = grandTotal
	meta.Planes = map[string]int{}
	now := time.Now().UTC()
	switch format {
	case "csv":
		limit := companyAssetExportCSVMaxRows
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		writtenAll := 0
		for _, spec := range companyExportPlanes {
			entry, err := zw.Create(spec.CSVName)
			if err != nil {
				return nil, "", "", meta, err
			}
			_, _ = entry.Write([]byte{0xEF, 0xBB, 0xBF})
			remaining := limit - writtenAll
			if remaining < 0 {
				remaining = 0
			}
			var written int
			if spec.Plane == db.AssetPlaneExternal {
				written, err = s.writeExternalCompanyCSV(ctx, csv.NewWriter(entry), as, companyID, remaining, progress, writtenAll, grandTotal)
			} else if hasScope {
				written, err = s.writePlaneCSVRows(ctx, planes, db.AssetPlaneFilter{Plane: spec.Plane, Owner: scope}, "", csv.NewWriter(entry), remaining, progress, writtenAll, grandTotal)
			} else {
				cw := csv.NewWriter(entry)
				err = writeCSVHeader(cw, planeExportColumns())
				cw.Flush()
				if err == nil {
					err = cw.Error()
				}
			}
			if err != nil {
				return nil, "", "", meta, err
			}
			writtenAll += written
			meta.Planes[spec.Plane] = written
		}
		if err := zw.Close(); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = writtenAll
		meta.Truncated = grandTotal > writtenAll
		return buf.Bytes(), companyAssetsExportFilenameV2(companyID, "zip", now), "application/zip", meta, nil
	case "json":
		written := 0
		planePayloads := map[string]json.RawMessage{}
		appendRecord := func(target []byte, first *bool, record map[string]any) ([]byte, error) {
			raw, err := json.Marshal(record)
			if err != nil {
				return target, err
			}
			if !*first {
				target = append(target, ',')
			}
			*first = false
			return append(target, raw...), nil
		}

		external := []byte{'['}
		first := true
		query := assetListQuery{companyID: companyID, sort: db.DefaultAssetSort()}
		page, total, err := queryAssetList(as, query, assetExportPageSize, 0)
		if err != nil {
			return nil, "", "", meta, err
		}
		externalWritten := 0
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
				external, err = appendRecord(external, &first, record)
				if err != nil {
					return nil, "", "", meta, err
				}
				written++
				externalWritten++
			}
			if written >= assetExportMaxRows || offset+assetExportPageSize >= total {
				break
			}
			if err := progress(written, grandTotal); err != nil {
				return nil, "", "", meta, err
			}
			page, _, err = queryAssetList(as, query, assetExportPageSize, offset+assetExportPageSize)
			if err != nil {
				return nil, "", "", meta, err
			}
		}
		external = append(external, ']')
		planePayloads[db.AssetPlaneExternal] = external
		meta.Planes[db.AssetPlaneExternal] = externalWritten

		for _, plane := range []string{db.AssetPlaneIntranet, db.AssetPlaneCloud} {
			payload := []byte{'['}
			first := true
			planeWritten := 0
			if hasScope {
				exp, err := planes.BeginAssetPlaneExportContext(ctx, db.AssetPlaneFilter{Plane: plane, Owner: scope}, assetExportPageSize)
				if err != nil {
					return nil, "", "", meta, err
				}
				for written < assetExportMaxRows {
					items, err := exp.NextPage()
					if err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
					if len(items) == 0 {
						break
					}
					for _, item := range items {
						if written >= assetExportMaxRows {
							break
						}
						record, err := planeExportCells(item)
						if err != nil {
							_ = exp.Close()
							return nil, "", "", meta, err
						}
						payload, err = appendRecord(payload, &first, record)
						if err != nil {
							_ = exp.Close()
							return nil, "", "", meta, err
						}
						written++
						planeWritten++
					}
					if err := progress(written, grandTotal); err != nil {
						_ = exp.Close()
						return nil, "", "", meta, err
					}
				}
				_ = exp.Close()
			}
			payload = append(payload, ']')
			planePayloads[plane] = payload
			meta.Planes[plane] = planeWritten
		}
		output, err := json.Marshal(struct {
			FieldSchema string                     `json:"field_schema"`
			CompanyID   int64                      `json:"company_id"`
			CompanyName string                     `json:"company_name"`
			GeneratedAt string                     `json:"generated_at"`
			Planes      map[string]json.RawMessage `json:"planes"`
		}{
			FieldSchema: assetExportFieldSchema,
			CompanyID:   companyID,
			CompanyName: company.Name,
			GeneratedAt: now.Format(time.RFC3339),
			Planes:      planePayloads,
		})
		if err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = written
		meta.Truncated = grandTotal > written
		return output, companyAssetsExportFilenameV2(companyID, "json", now), "application/json; charset=utf-8", meta, nil
	case "xlsx":
		f := excelize.NewFile()
		defer f.Close()
		headerStyle, _ := f.NewStyle(&excelize.Style{
			Font: &excelize.Font{Bold: true, Color: "FFFFFF", Size: 10},
			Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F2937"}},
		})
		labelStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
		_ = f.SetSheetName("Sheet1", "Summary")
		summary, _ := f.NewStreamWriter("Summary")
		_ = summary.SetRow("A1", []any{"Suncrow company asset export"})
		_ = summary.SetRow("A2", []any{excelize.Cell{Value: "Company", StyleID: labelStyle}, company.Name})
		_ = summary.SetRow("A3", []any{excelize.Cell{Value: "Field schema", StyleID: labelStyle}, assetExportFieldSchema})
		_ = summary.SetRow("A4", []any{excelize.Cell{Value: "Total assets", StyleID: labelStyle}, grandTotal})
		summaryRow := 6
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{"Plane", "Assets"})
		summaryRow++
		written := 0
		limit := assetExportXLSXMaxRows
		planeColumns := planeExportColumns()
		planeHeader := make([]any, len(planeColumns))
		for i, column := range planeColumns {
			planeHeader[i] = excelize.Cell{Value: column.Name, StyleID: headerStyle}
		}
		for _, spec := range companyExportPlanes {
			if _, err := f.NewSheet(spec.Plane); err != nil {
				return nil, "", "", meta, err
			}
			sw, err := f.NewStreamWriter(spec.Plane)
			if err != nil {
				return nil, "", "", meta, err
			}
			var sheetAreaStart = written
			rowNumber := 2
			if spec.Plane == db.AssetPlaneExternal {
				if err := sw.SetRow("A1", externalXLSXHeader(headerStyle)); err != nil {
					return nil, "", "", meta, err
				}
				query := assetListQuery{companyID: companyID, sort: db.DefaultAssetSort()}
				page, total, err := queryAssetList(as, query, assetExportPageSize, 0)
				if err != nil {
					return nil, "", "", meta, err
				}
				for offset := 0; written < limit; offset += assetExportPageSize {
					if len(page) == 0 {
						break
					}
					if err := as.AttachExportOwnership(ctx, page); err != nil {
						return nil, "", "", meta, err
					}
					for _, asset := range page {
						if written >= limit {
							break
						}
						record, err := externalAssetExportRecord(asset)
						if err != nil {
							return nil, "", "", meta, err
						}
						row := externalXLSXRow(record)
						if err := validateXLSXRow(row); err != nil {
							return nil, "", "", meta, err
						}
						if err := sw.SetRow(fmt.Sprintf("A%d", rowNumber), row); err != nil {
							return nil, "", "", meta, err
						}
						rowNumber++
						written++
					}
					if written >= limit || offset+assetExportPageSize >= total {
						break
					}
					if err := progress(written, grandTotal); err != nil {
						return nil, "", "", meta, err
					}
					page, _, err = queryAssetList(as, query, assetExportPageSize, offset+assetExportPageSize)
					if err != nil {
						return nil, "", "", meta, err
					}
				}
			} else {
				if err := sw.SetRow("A1", planeHeader); err != nil {
					return nil, "", "", meta, err
				}
				if hasScope {
					exp, err := planes.BeginAssetPlaneExportContext(ctx, db.AssetPlaneFilter{Plane: spec.Plane, Owner: scope}, assetExportPageSize)
					if err != nil {
						return nil, "", "", meta, err
					}
					for written < limit {
						page, err := exp.NextPage()
						if err != nil {
							_ = exp.Close()
							return nil, "", "", meta, err
						}
						if len(page) == 0 {
							break
						}
						for _, item := range page {
							if written >= limit {
								break
							}
							cells, err := planeExportCells(item)
							if err != nil {
								_ = exp.Close()
								return nil, "", "", meta, err
							}
							row := planeXLSXRow(cells, planeColumns)
							if err := validateXLSXRow(row); err != nil {
								_ = exp.Close()
								return nil, "", "", meta, err
							}
							if err := sw.SetRow(fmt.Sprintf("A%d", rowNumber), row); err != nil {
								_ = exp.Close()
								return nil, "", "", meta, err
							}
							rowNumber++
							written++
						}
						if err := progress(written, grandTotal); err != nil {
							_ = exp.Close()
							return nil, "", "", meta, err
						}
					}
					_ = exp.Close()
				}
			}
			meta.Planes[spec.Plane] = written - sheetAreaStart
			_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{spec.Plane, written - sheetAreaStart})
			summaryRow++
			_ = sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
			if err := sw.Flush(); err != nil {
				return nil, "", "", meta, err
			}
			if spec.Plane == db.AssetPlaneExternal {
				lastCol, _ := excelize.ColumnNumberToName(len(externalAssetExportColumnsV2))
				end := rowNumber - 1
				if end < 1 {
					end = 1
				}
				_ = f.AutoFilter(spec.Plane, fmt.Sprintf("A1:%s%d", lastCol, end), nil)
			} else {
				lastCol, _ := excelize.ColumnNumberToName(len(planeColumns))
				end := rowNumber - 1
				if end < 1 {
					end = 1
				}
				_ = f.AutoFilter(spec.Plane, fmt.Sprintf("A1:%s%d", lastCol, end), nil)
			}
		}
		if err := summary.Flush(); err != nil {
			return nil, "", "", meta, err
		}
		var buf bytes.Buffer
		if err := f.Write(&buf); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = written
		meta.Truncated = grandTotal > written
		return buf.Bytes(), companyAssetsExportFilenameV2(companyID, "xlsx", now), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", meta, nil
	default:
		return nil, "", "", meta, fmt.Errorf("unsupported export format %q", format)
	}
}
