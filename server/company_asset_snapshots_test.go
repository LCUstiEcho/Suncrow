package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

func TestCompanyAssetSnapshotsHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}

	marker := fmt.Sprintf("company-snapshot-%d", time.Now().UnixNano())
	companyID, _, err := m.pg.Companies().UpsertCompany(marker, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })

	if _, err := m.pg.Exec(`INSERT INTO assets(type, domain, root_domain, company_id)
VALUES ('subdomain', $1, $1, $2)`, "snap."+marker+".test", companyID); err != nil {
		t.Fatal(err)
	}

	idPath := strconv.FormatInt(companyID, 10)
	create := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/companies/"+idPath+"/asset-snapshots", strings.NewReader(body))
		req.SetPathValue("id", idPath)
		rec := httptest.NewRecorder()
		s.createCompanyAssetSnapshot(rec, req)
		return rec
	}

	rec := create(`{"note":"baseline"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create snapshot status=%d body=%s", rec.Code, rec.Body.String())
	}
	var first db.CompanyAssetSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.CompanyID != companyID || first.Note != "baseline" || first.ID == 0 {
		t.Fatalf("created snapshot = %+v", first)
	}
	if first.Summary.Planes.External != 1 || first.Summary.Planes.Total != 1 {
		t.Fatalf("created snapshot planes = %+v, want external=1 total=1", first.Summary.Planes)
	}
	if first.Summary.Priority == nil || first.Summary.Relations == nil {
		t.Fatalf("snapshot summary blocks missing: %+v", first.Summary)
	}

	// Empty body is allowed (note defaults to "").
	rec = create("")
	if rec.Code != http.StatusCreated {
		t.Fatalf("empty body status=%d body=%s", rec.Code, rec.Body.String())
	}
	var second db.CompanyAssetSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}

	// 501-rune note -> 400 snapshot_note_too_long.
	rec = create(`{"note":"` + strings.Repeat("a", db.CompanyAssetSnapshotNoteMaxRunes+1) + `"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "snapshot_note_too_long") {
		t.Fatalf("long note status=%d body=%s", rec.Code, rec.Body.String())
	}

	list := func(company int64) *httptest.ResponseRecorder {
		path := strconv.FormatInt(company, 10)
		req := httptest.NewRequest(http.MethodGet, "/api/companies/"+path+"/asset-snapshots", nil)
		req.SetPathValue("id", path)
		rec := httptest.NewRecorder()
		s.listCompanyAssetSnapshots(rec, req)
		return rec
	}
	rec = list(companyID)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		CompanyID int64                     `json:"company_id"`
		Snapshots []db.CompanyAssetSnapshot `json:"snapshots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.CompanyID != companyID || len(listed.Snapshots) != 2 || listed.Snapshots[0].ID != second.ID {
		t.Fatalf("listed snapshots = %+v", listed)
	}

	get := func(company int64, sid string) *httptest.ResponseRecorder {
		path := strconv.FormatInt(company, 10)
		req := httptest.NewRequest(http.MethodGet, "/api/companies/"+path+"/asset-snapshots/"+sid, nil)
		req.SetPathValue("id", path)
		req.SetPathValue("sid", sid)
		rec := httptest.NewRecorder()
		s.getCompanyAssetSnapshot(rec, req)
		return rec
	}
	rec = get(companyID, strconv.FormatInt(first.ID, 10))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec = get(companyID, "999999999"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown snapshot status=%d body=%s", rec.Code, rec.Body.String())
	}
	missingCompany := int64(900000000000000 + time.Now().UnixNano()%1000000)
	if rec = list(missingCompany); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown company list status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec = createFor(s, missingCompany, `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown company create status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func createFor(s *Server, company int64, body string) *httptest.ResponseRecorder {
	path := strconv.FormatInt(company, 10)
	req := httptest.NewRequest(http.MethodPost, "/api/companies/"+path+"/asset-snapshots", strings.NewReader(body))
	req.SetPathValue("id", path)
	rec := httptest.NewRecorder()
	s.createCompanyAssetSnapshot(rec, req)
	return rec
}

func TestCompanyAssetsExportHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}

	marker := fmt.Sprintf("company-export-%d", time.Now().UnixNano())
	companyID, _, err := m.pg.Companies().UpsertCompany(marker, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })
	if _, err := m.pg.Exec(`INSERT INTO assets(type, domain, root_domain, company_id)
VALUES ('subdomain', $1, $1, $2)`, "export."+marker+".test", companyID); err != nil {
		t.Fatal(err)
	}

	path := strconv.FormatInt(companyID, 10)
	call := func(company string, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/companies/"+company+"/assets/export"+query, nil)
		req.SetPathValue("id", company)
		rec := httptest.NewRecorder()
		s.exportCompanyAssets(rec, req)
		return rec
	}

	// Default format is xlsx with three plane sheets named external / intranet / cloud.
	rec := call(path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("xlsx status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Fatalf("xlsx content-type = %q", ct)
	}
	filenamePrefix := fmt.Sprintf("suncrow-company-%d-assets-", companyID)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, filenamePrefix) || !strings.Contains(cd, ".xlsx") {
		t.Fatalf("xlsx content-disposition = %q, want %s<stamp>.xlsx", cd, filenamePrefix)
	}
	book, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open xlsx: %v", err)
	}
	defer book.Close()
	sheets := book.GetSheetList()
	if len(sheets) != 4 || sheets[0] != "Summary" || sheets[1] != "external" || sheets[2] != "intranet" || sheets[3] != "cloud" {
		t.Fatalf("xlsx sheets = %v, want [Summary external intranet cloud]", sheets)
	}
	rows, err := book.GetRows("external")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0][0] != "id" || !strings.Contains(strings.Join(rows[1], ","), "export."+marker+".test") {
		t.Fatalf("external sheet rows = %v", rows)
	}
	intranetRows, err := book.GetRows("intranet")
	if err != nil {
		t.Fatal(err)
	}
	if len(intranetRows) != 1 || intranetRows[0][0] != "ref_id" {
		t.Fatalf("intranet sheet rows = %v, want header only", intranetRows)
	}

	// format=csv returns a zip with one UTF-8 BOM CSV per plane.
	rec = call(path, "?format=csv")
	if rec.Code != http.StatusOK {
		t.Fatalf("zip status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("zip content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, filenamePrefix) || !strings.Contains(cd, ".zip") {
		t.Fatalf("zip content-disposition = %q, want %s<stamp>.zip", cd, filenamePrefix)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	names := []string{}
	contents := map[string][]byte{}
	for _, file := range zr.File {
		names = append(names, file.Name)
		rc, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		contents[file.Name] = raw
	}
	wantNames := []string{"assets-external.csv", "assets-intranet.csv", "assets-cloud.csv"}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("zip entries = %v, want %v", names, wantNames)
	}
	for _, name := range wantNames {
		raw := contents[name]
		if len(raw) < 3 || raw[0] != 0xEF || raw[1] != 0xBB || raw[2] != 0xBF {
			t.Fatalf("%s missing UTF-8 BOM", name)
		}
	}
	externalCSV := string(contents["assets-external.csv"])
	if !strings.HasPrefix(externalCSV[3:], "id,type,company_id") || !strings.Contains(externalCSV, "export."+marker+".test") {
		t.Fatalf("external csv content = %q", externalCSV)
	}

	// format=json returns one document grouped by plane, using the shared v2 schema.
	rec = call(path, "?format=json")
	if rec.Code != http.StatusOK {
		t.Fatalf("json status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("json content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, filenamePrefix) || !strings.Contains(cd, ".json") {
		t.Fatalf("json content-disposition = %q, want %s<stamp>.json", cd, filenamePrefix)
	}
	var document struct {
		FieldSchema string                      `json:"field_schema"`
		CompanyID   int64                       `json:"company_id"`
		CompanyName string                      `json:"company_name"`
		GeneratedAt string                      `json:"generated_at"`
		Planes      map[string][]map[string]any `json:"planes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &document); err != nil {
		t.Fatalf("decode json export: %v", err)
	}
	if document.FieldSchema != assetExportFieldSchema || document.CompanyID != companyID || document.GeneratedAt == "" {
		t.Fatalf("json header = %+v", document)
	}
	if len(document.Planes["external"]) != 1 || len(document.Planes["intranet"]) != 0 || len(document.Planes["cloud"]) != 0 {
		t.Fatalf("json planes = %+v", document.Planes)
	}
	externalJSON := document.Planes["external"][0]
	if externalJSON["domain"] != "export."+marker+".test" {
		t.Fatalf("json external record domain = %#v", externalJSON["domain"])
	}
	if _, ok := externalJSON["task_ids"]; !ok {
		t.Fatal("json external record is missing complete v2 field task_ids")
	}

	// Invalid format -> 400 invalid_format; unknown company -> 404.
	if rec = call(path, "?format=pdf"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_format") {
		t.Fatalf("invalid format status=%d body=%s", rec.Code, rec.Body.String())
	}
	missing := strconv.FormatInt(900000000000000+time.Now().UnixNano()%1000000, 10)
	if rec = call(missing, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown company export status=%d body=%s", rec.Code, rec.Body.String())
	}
}
