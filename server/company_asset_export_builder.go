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

// companyExportSheet describes one per-type table inside the company export.
// Every plane is split by asset type so a single sheet never mixes domains,
// IPs, services and endpoints with a shared, mostly-empty column layout.
type companyExportSheet struct {
	Plane string
	Kind  string
	Sheet string
	CSV   string
}

var companyExportSheetLayout = func() []companyExportSheet {
	out := make([]companyExportSheet, 0, 16)
	for _, sheet := range assetXLSXSheets {
		out = append(out, companyExportSheet{
			Plane: db.AssetPlaneExternal, Kind: sheet.Type,
			Sheet: "external_" + sheet.Type, CSV: "assets-external-" + sheet.Type + ".csv",
		})
	}
	for _, plane := range []string{db.AssetPlaneIntranet, db.AssetPlaneCloud} {
		for _, kind := range db.AssetPlaneKinds(plane) {
			out = append(out, companyExportSheet{
				Plane: plane, Kind: kind,
				Sheet: plane + "_" + kind, CSV: "assets-" + plane + "-" + kind + ".csv",
			})
		}
	}
	return out
}()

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
	sheetTotals := make(map[string]int, len(companyExportSheetLayout))
	grandTotal := 0
	for _, spec := range companyExportSheetLayout {
		total := 0
		if spec.Plane == db.AssetPlaneExternal {
			total, err = as.CountByCompany(companyID, spec.Kind, db.AssetListFilter{})
		} else if hasScope {
			exp, expErr := planes.BeginAssetPlaneExportContext(ctx,
				db.AssetPlaneFilter{Plane: spec.Plane, Owner: scope, Type: spec.Kind}, assetExportPageSize)
			if expErr != nil {
				return nil, "", "", meta, expErr
			}
			total = exp.Total()
			_ = exp.Close()
		}
		if err != nil {
			return nil, "", "", meta, err
		}
		sheetTotals[spec.Sheet] = total
		grandTotal += total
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
		for _, spec := range companyExportSheetLayout {
			entry, err := zw.Create(spec.CSV)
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
				query := assetListQuery{companyID: companyID, typ: spec.Kind, sort: db.DefaultAssetSort()}
				_, written, err = s.writeExternalAssetsCSV(ctx, csv.NewWriter(entry), as, query, remaining, func(done, _ int) error {
					return progress(writtenAll+done, grandTotal)
				}, nil)
			} else if hasScope {
				written, err = s.writePlaneCSVRows(ctx, planes, db.AssetPlaneFilter{Plane: spec.Plane, Owner: scope}, spec.Kind, csv.NewWriter(entry), remaining, progress, writtenAll, grandTotal)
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
			meta.Planes[spec.Plane] += written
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
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{
			excelize.Cell{Value: "Plane", StyleID: headerStyle},
			excelize.Cell{Value: "Asset type", StyleID: headerStyle},
			excelize.Cell{Value: "Sheet", StyleID: headerStyle},
			excelize.Cell{Value: "Assets", StyleID: headerStyle},
		})
		summaryRow++
		written := 0
		limit := assetExportXLSXMaxRows
		planeColumns := planeExportColumns()
		planeHeader := make([]any, len(planeColumns))
		for i, column := range planeColumns {
			planeHeader[i] = excelize.Cell{Value: column.Name, StyleID: headerStyle}
		}
		for _, spec := range companyExportSheetLayout {
			_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow), []any{
				spec.Plane, spec.Kind, spec.Sheet, sheetTotals[spec.Sheet],
			})
			summaryRow++
			if _, err := f.NewSheet(spec.Sheet); err != nil {
				return nil, "", "", meta, err
			}
			sw, err := f.NewStreamWriter(spec.Sheet)
			if err != nil {
				return nil, "", "", meta, err
			}
			sheetWritten := 0
			rowNumber := 2
			var lastColName string
			if spec.Plane == db.AssetPlaneExternal {
				if err := sw.SetRow("A1", externalXLSXHeader(headerStyle)); err != nil {
					return nil, "", "", meta, err
				}
				query := assetListQuery{companyID: companyID, typ: spec.Kind, sort: db.DefaultAssetSort()}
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
						sheetWritten++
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
				lastColName, _ = excelize.ColumnNumberToName(len(externalAssetExportColumnsV2))
			} else {
				if err := sw.SetRow("A1", planeHeader); err != nil {
					return nil, "", "", meta, err
				}
				if hasScope {
					exp, err := planes.BeginAssetPlaneExportContext(ctx,
						db.AssetPlaneFilter{Plane: spec.Plane, Owner: scope, Type: spec.Kind}, assetExportPageSize)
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
							sheetWritten++
						}
						if err := progress(written, grandTotal); err != nil {
							_ = exp.Close()
							return nil, "", "", meta, err
						}
					}
					_ = exp.Close()
				}
				lastColName, _ = excelize.ColumnNumberToName(len(planeColumns))
			}
			meta.Planes[spec.Plane] += sheetWritten
			_ = sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
			if err := sw.Flush(); err != nil {
				return nil, "", "", meta, err
			}
			end := rowNumber - 1
			if end < 1 {
				end = 1
			}
			_ = f.AutoFilter(spec.Sheet, fmt.Sprintf("A1:%s%d", lastColName, end), nil)
		}
		_ = summary.SetRow(fmt.Sprintf("A%d", summaryRow+1), []any{
			excelize.Cell{Value: "Total", StyleID: labelStyle}, "", "", grandTotal,
		})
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
