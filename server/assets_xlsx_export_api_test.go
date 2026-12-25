package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestAssetXLSXExportByCompanyAndType(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("xlsx-export-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.Companies().DeleteCompany(companyID) })

	rootDomain := fmt.Sprintf("xlsx-root-%d.example.com", suffix)
	serviceDomain := fmt.Sprintf("xlsx-svc-%d.example.com", suffix)
	if _, err := h.s.m.pg.Exec(`
INSERT INTO assets(type, domain, root_domain, company_id, company_source)
VALUES ('root_domain', $1, $1, $2, 'explicit')`, rootDomain, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.m.pg.Exec(`
INSERT INTO assets(type, domain, root_domain, url, service_type, status_code, company_id, company_source)
VALUES ('service', $1, $1, $2, 'http', 200, $3, 'explicit')`,
		serviceDomain, "https://"+serviceDomain+"/", companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE domain IN ($1, $2)`, rootDomain, serviceDomain)
	})

	rec, _ := h.do(
		http.MethodGet,
		fmt.Sprintf("/api/assets/export?format=xlsx&company_id=%d&types=root_domain,service", companyID),
		h.token,
		nil,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("xlsx export: %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "spreadsheetml.sheet") {
		t.Fatalf("xlsx content type = %q", ct)
	}
	companyName := fmt.Sprintf("xlsx-export-%d", suffix)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "suncrow-assets-"+companyName+"-") {
		t.Fatalf("xlsx content-disposition = %q", cd)
	}
	if !strings.HasPrefix(rec.Body.String(), "PK") {
		t.Fatalf("xlsx body does not look like a zip archive")
	}

	f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open xlsx: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	for _, want := range []string{"Summary", "Root domains", "Services"} {
		if !containsString(sheets, want) {
			t.Fatalf("missing sheet %q in %v", want, sheets)
		}
	}
	if containsString(sheets, "IP") {
		t.Fatalf("unselected sheet IP was exported: %v", sheets)
	}
	rows, err := f.GetRows("Services")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 || !rowsContain(rows, serviceDomain) {
		t.Fatalf("services sheet missing fixture: %v", rows)
	}
	width, err := f.GetColWidth("Services", "D")
	if err != nil || width < 30 {
		t.Fatalf("Services column D width = %v, err = %v", width, err)
	}
	summary, err := f.GetRows("Summary")
	if err != nil {
		t.Fatal(err)
	}
	if !rowsContain(summary, fmt.Sprintf("xlsx-export-%d", suffix)) {
		t.Fatalf("summary missing company: %v", summary)
	}

	rec, _ = h.do(
		http.MethodGet,
		fmt.Sprintf("/api/assets/export?format=xlsx&company_id=%d", companyID),
		h.token,
		nil,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("xlsx company export: %d %s", rec.Code, rec.Body.String())
	}
	allTypes, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open default xlsx: %v", err)
	}
	for _, want := range []string{"Summary", "Root domains", "IP", "Services"} {
		if !containsString(allTypes.GetSheetList(), want) {
			t.Fatalf("missing default sheet %q in %v", want, allTypes.GetSheetList())
		}
	}
	_ = allTypes.Close()

	rec, _ = h.do(
		http.MethodGet,
		fmt.Sprintf("/api/assets/export?format=csv&company_id=%d", companyID),
		h.token,
		nil,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("csv company export: %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/zip") {
		t.Fatalf("csv company export content type = %q", ct)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("open csv company export zip: %v", err)
	}
	wantEntries := map[string]string{
		"assets-external-root_domain.csv": rootDomain,
		"assets-external-service.csv":     serviceDomain,
	}
	foundEntries := map[string]bool{}
	for _, entry := range zr.File {
		want, ok := wantEntries[entry.Name]
		if !ok {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			t.Fatalf("open zip entry %q: %v", entry.Name, err)
		}
		body, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatalf("read zip entry %q: %v", entry.Name, err)
		}
		if !strings.Contains(string(body), want) {
			t.Fatalf("csv company export entry %q missing %q", entry.Name, want)
		}
		foundEntries[entry.Name] = true
	}
	for name := range wantEntries {
		if !foundEntries[name] {
			t.Fatalf("csv company export missing %q", name)
		}
	}

	rec, _ = h.do(
		http.MethodGet,
		fmt.Sprintf("/api/assets/export?format=json&company_id=%d", companyID),
		h.token,
		nil,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("json company export: %d %s", rec.Code, rec.Body.String())
	}
	var exported []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatalf("decode json company export: %v", err)
	}
	if len(exported) < 2 {
		t.Fatalf("json company export returned %d assets", len(exported))
	}

	rec, _ = h.do(http.MethodGet, "/api/assets/export?format=xlsx", h.token, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("xlsx without scope: %d %s", rec.Code, rec.Body.String())
	}
}

func rowsContain(rows [][]string, want string) bool {
	for _, row := range rows {
		for _, cell := range row {
			if cell == want {
				return true
			}
		}
	}
	return false
}
