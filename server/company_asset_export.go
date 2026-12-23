package server

import (
	"archive/zip"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

const companyAssetExportCSVMaxRows = assetExportMaxRows

var companyExportPlanes = []struct {
	Plane   string
	CSVName string
}{
	{Plane: db.AssetPlaneExternal, CSVName: "assets-external.csv"},
	{Plane: db.AssetPlaneIntranet, CSVName: "assets-intranet.csv"},
	{Plane: db.AssetPlaneCloud, CSVName: "assets-cloud.csv"},
}

type companyAssetExportScope struct {
	Scope    db.AssetOwnerScope
	HasScope bool
}

// companyExportPlaneTotal returns the planned row count for one plane.
func companyExportPlaneTotal(as *db.AssetStore, store *db.AssetPlaneStore, companyID int64, scope companyAssetExportScope, plane string) (int, error) {
	if plane == db.AssetPlaneExternal {
		return as.CountByCompany(companyID, "", db.AssetListFilter{})
	}
	if !scope.HasScope {
		return 0, nil
	}
	exp, err := store.BeginAssetPlaneExport(db.AssetPlaneFilter{Plane: plane, Owner: scope.Scope}, assetExportPageSize)
	if err != nil {
		return 0, err
	}
	total := exp.Total()
	_ = exp.Close()
	return total, nil
}

// GET /api/companies/{id}/assets/export?format=xlsx|csv
func (s *Server) exportCompanyAssetsLegacy(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	store := s.assetPlaneStore()
	cs := s.companyStore()
	if as == nil || store == nil || cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "xlsx"
	}
	if format != "xlsx" && format != "csv" {
		writeErr(w, http.StatusBadRequest, "invalid_format")
		return
	}
	company, err := cs.GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}
	exportScope := companyAssetExportScope{}
	scope, scopeErr := store.ResolveOwnerScope("", id, false)
	switch {
	case errors.Is(scopeErr, db.ErrAssetOwnerScopeNotFound):
	case scopeErr != nil:
		writeErr(w, http.StatusInternalServerError, scopeErr.Error())
		return
	default:
		exportScope = companyAssetExportScope{Scope: scope, HasScope: true}
	}
	if format == "csv" {
		s.exportCompanyAssetsZIP(w, as, store, id, exportScope)
		return
	}
	s.exportCompanyAssetsXLSX(w, as, store, id, exportScope)
}

func companyAssetsExportFilename(companyID int64, ext string) string {
	return fmt.Sprintf("company-%d-assets-%s.%s", companyID, time.Now().UTC().Format("20060102"), ext)
}

func (s *Server) exportCompanyAssetsXLSX(w http.ResponseWriter, as *db.AssetStore, store *db.AssetPlaneStore, companyID int64, exportScope companyAssetExportScope) {
	type planeState struct {
		spec struct {
			Plane   string
			CSVName string
		}
		exp   *db.AssetPlaneExporter
		total int
	}

	// Totals first: they decide the truncation header before any byte is sent.
	externalTotal, err := companyExportPlaneTotal(as, store, companyID, exportScope, db.AssetPlaneExternal)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	stateByPlane := map[string]*planeState{}
	defer func() {
		for _, state := range stateByPlane {
			if state.exp != nil {
				_ = state.exp.Close()
			}
		}
	}()
	grandTotal := externalTotal
	for _, spec := range companyExportPlanes {
		if spec.Plane == db.AssetPlaneExternal {
			continue
		}
		state := &planeState{spec: spec}
		if exportScope.HasScope {
			exp, expErr := store.BeginAssetPlaneExport(db.AssetPlaneFilter{Plane: spec.Plane, Owner: exportScope.Scope}, assetExportPageSize)
			if expErr != nil {
				writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(expErr.Error(), nil))
				return
			}
			state.exp = exp
			state.total = exp.Total()
		}
		stateByPlane[spec.Plane] = state
		grandTotal += state.total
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

	written := 0
	lastColBySheet := map[string]string{}
	maxRowBySheet := map[string]int{}

	// External sheet.
	{
		const sheet = "external"
		if err := f.SetSheetName("Sheet1", sheet); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sw, err := f.NewStreamWriter(sheet)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := sw.SetRow("A1", assetXLSXHeaderCells(headerStyle)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		rowNumber := 2
		for offset := 0; written < assetExportXLSXMaxRows && offset < externalTotal; offset += assetExportPageSize {
			page, err := as.QueryByCompanySorted(companyID, "", assetExportPageSize, offset, db.DefaultAssetSort(), db.AssetListFilter{})
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if len(page) == 0 {
				break
			}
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
		}
		_ = sw.SetColWidth(1, 3, 12)
		_ = sw.SetColWidth(4, 5, 28)
		_ = sw.SetColWidth(8, 8, 42)
		_ = sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
		if err := sw.Flush(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		lastCol, _ := excelize.ColumnNumberToName(len(assetExportColumns))
		lastColBySheet[sheet] = lastCol
		maxRowBySheet[sheet] = rowNumber - 1
	}

	// Intranet / cloud sheets share the plane column layout.
	planeColumns := assetPlaneExportColumns()
	planeHeader := make([]any, len(planeColumns))
	for i, column := range planeColumns {
		planeHeader[i] = excelize.Cell{Value: column, StyleID: headerStyle}
	}
	planeLastCol, err := excelize.ColumnNumberToName(len(planeColumns))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, spec := range companyExportPlanes {
		if spec.Plane == db.AssetPlaneExternal {
			continue
		}
		if _, err := f.NewSheet(spec.Plane); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		sw, err := f.NewStreamWriter(spec.Plane)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := sw.SetRow("A1", planeHeader); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		rowNumber := 2
		state := stateByPlane[spec.Plane]
		if state.exp != nil {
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
					cells := make([]any, 0, len(planeColumns))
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
		lastColBySheet[spec.Plane] = planeLastCol
		maxRowBySheet[spec.Plane] = rowNumber - 1
	}
	for _, spec := range companyExportPlanes {
		end := maxRowBySheet[spec.Plane]
		if end < 1 {
			end = 1
		}
		_ = f.AutoFilter(spec.Plane, fmt.Sprintf("A1:%s%d", lastColBySheet[spec.Plane], end), nil)
	}

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", companyAssetsExportFilename(companyID, "xlsx")))
	if truncated {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	if err := f.Write(w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) exportCompanyAssetsZIP(w http.ResponseWriter, as *db.AssetStore, store *db.AssetPlaneStore, companyID int64, exportScope companyAssetExportScope) {
	externalTotal, err := companyExportPlaneTotal(as, store, companyID, exportScope, db.AssetPlaneExternal)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	exporters := map[string]*db.AssetPlaneExporter{}
	defer func() {
		for _, exp := range exporters {
			_ = exp.Close()
		}
	}()
	grandTotal := externalTotal
	for _, spec := range companyExportPlanes {
		if spec.Plane == db.AssetPlaneExternal || !exportScope.HasScope {
			continue
		}
		exp, expErr := store.BeginAssetPlaneExport(db.AssetPlaneFilter{Plane: spec.Plane, Owner: exportScope.Scope}, assetExportPageSize)
		if expErr != nil {
			writeErr(w, http.StatusInternalServerError, sanitizeAssetPlaneError(expErr.Error(), nil))
			return
		}
		exporters[spec.Plane] = exp
		grandTotal += exp.Total()
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", companyAssetsExportFilename(companyID, "zip")))
	if grandTotal > companyAssetExportCSVMaxRows {
		w.Header().Set("X-Suncrow-Truncated", "1")
	}
	zw := zip.NewWriter(w)
	defer zw.Close()

	written := 0
	for _, spec := range companyExportPlanes {
		entry, err := zw.Create(spec.CSVName)
		if err != nil {
			return
		}
		if _, err := entry.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			return
		}
		csvw := csv.NewWriter(entry)
		if spec.Plane == db.AssetPlaneExternal {
			_ = csvw.Write(assetExportColumns)
			for offset := 0; written < companyAssetExportCSVMaxRows && offset < externalTotal; offset += assetExportPageSize {
				page, err := as.QueryByCompanySorted(companyID, "", assetExportPageSize, offset, db.DefaultAssetSort(), db.AssetListFilter{})
				if err != nil {
					csvw.Flush()
					return
				}
				if len(page) == 0 {
					break
				}
				for _, asset := range page {
					if written >= companyAssetExportCSVMaxRows {
						break
					}
					_ = csvw.Write(assetCSVRow(asset))
					written++
				}
			}
			csvw.Flush()
			continue
		}
		_ = csvw.Write(assetPlaneExportColumns())
		if exp := exporters[spec.Plane]; exp != nil {
			for written < companyAssetExportCSVMaxRows {
				page, err := exp.NextPage()
				if err != nil || len(page) == 0 {
					break
				}
				for _, item := range page {
					if written >= companyAssetExportCSVMaxRows {
						break
					}
					_ = csvw.Write(assetPlaneExportCSVRow(item))
					written++
				}
			}
		}
		csvw.Flush()
	}
}
