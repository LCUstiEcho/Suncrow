package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

func companyAssetsExportFilenameV2(companyID int64, companyName, ext string, now time.Time) string {
	return "suncrow-company-" + exportCompanyLabel(companyID, companyName) + "-assets-" +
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
		return buf.Bytes(), companyAssetsExportFilenameV2(companyID, company.Name, "zip", now), "application/zip", meta, nil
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
		return output, companyAssetsExportFilenameV2(companyID, company.Name, "json", now), "application/json; charset=utf-8", meta, nil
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
		limit := assetExportXLSXMaxRows
		summaryRows := make([]assetWorkbookCountRow, 0, len(companyExportSheetLayout))
		for _, spec := range companyExportSheetLayout {
			summaryRows = append(summaryRows, assetWorkbookCountRow{
				Plane: spec.Plane, Kind: spec.Kind, Sheet: spec.Sheet, Count: sheetTotals[spec.Sheet],
			})
		}
		exportStatus := "Complete"
		if grandTotal > limit {
			exportStatus = fmt.Sprintf("Truncated at %d assets", limit)
		}
		metaRows := []assetWorkbookMetaItem{
			{Label: "Company", Value: company.Name},
			{Label: "Company ID", Value: companyID},
			{Label: "Field schema", Value: assetExportFieldSchema},
			{Label: "Exported at", Value: now.Format(time.RFC3339)},
			{Label: "Total assets", Value: grandTotal},
			{Label: "Status", Value: exportStatus},
		}
		if err := writeAssetWorkbookSummary(
			summary,
			theme,
			"Suncrow Company Asset Export",
			company.Name+" · "+now.Format("2006-01-02 15:04 UTC"),
			metaRows,
			summaryRows,
			grandTotal,
		); err != nil {
			return nil, "", "", meta, err
		}
		if err := summary.Flush(); err != nil {
			return nil, "", "", meta, err
		}
		written := 0
		planeColumns := planeExportColumns()
		for _, spec := range companyExportSheetLayout {
			if _, err := f.NewSheet(spec.Sheet); err != nil {
				return nil, "", "", meta, err
			}
			if err := finishAssetWorkbookSheet(f, spec.Sheet, spec.Plane, spec.Kind); err != nil {
				return nil, "", "", meta, err
			}
			sw, err := f.NewStreamWriter(spec.Sheet)
			if err != nil {
				return nil, "", "", meta, err
			}
			sheetWritten := 0
			rowNumber := 2
			rowIndex := 0
			var lastColName string
			if spec.Plane == db.AssetPlaneExternal {
				if err := prepareAssetWorkbookDetailSheet(sw, externalAssetExportColumnsV2); err != nil {
					return nil, "", "", meta, err
				}
				if err := writeAssetWorkbookHeader(sw, externalAssetExportColumnsV2, theme); err != nil {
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
						if err := writeAssetWorkbookDataRow(sw, rowNumber, row, theme, rowIndex); err != nil {
							return nil, "", "", meta, err
						}
						rowNumber++
						rowIndex++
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
				if err := prepareAssetWorkbookDetailSheet(sw, planeColumns); err != nil {
					return nil, "", "", meta, err
				}
				if err := writeAssetWorkbookHeader(sw, planeColumns, theme); err != nil {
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
							if err := writeAssetWorkbookDataRow(sw, rowNumber, row, theme, rowIndex); err != nil {
								_ = exp.Close()
								return nil, "", "", meta, err
							}
							rowNumber++
							rowIndex++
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
			if err := sw.Flush(); err != nil {
				return nil, "", "", meta, err
			}
			end := rowNumber - 1
			if end < 1 {
				end = 1
			}
			_ = f.AutoFilter(spec.Sheet, fmt.Sprintf("A1:%s%d", lastColName, end), nil)
		}
		var buf bytes.Buffer
		if err := f.Write(&buf); err != nil {
			return nil, "", "", meta, err
		}
		meta.ExportedCount = written
		meta.Truncated = grandTotal > written
		return buf.Bytes(), companyAssetsExportFilenameV2(companyID, company.Name, "xlsx", now), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", meta, nil
	default:
		return nil, "", "", meta, fmt.Errorf("unsupported export format %q", format)
	}
}
