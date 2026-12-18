package db

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestImportScanOutputHTTPX(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("scan-import-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM scan_imports WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	host := fmt.Sprintf("import-%d.example", time.Now().UnixNano())
	url := "https://" + host
	defer d.Exec(`DELETE FROM assets WHERE url=$1 OR domain=$2 OR root_domain=$2`, url, host)

	body := []byte(fmt.Sprintf(`{"url":%q,"status_code":200,"title":"Imported","webserver":"nginx","tech":["PHP"],"jarm_hash":"jarm-test","content_length":32}`+"\n", url))
	item, duplicate, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "httpx-jsonl", Filename: "httpx.jsonl",
		ContentType: "application/x-ndjson", Content: body, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if duplicate {
		t.Fatal("first import reported duplicate")
	}
	if item.Status != scanImportStatusCompleted || item.AssetsCount == 0 || item.ObservationsCount == 0 {
		t.Fatalf("unexpected import result: %+v", item)
	}

	var assetID int64
	var sourceKind, sourceRef, webServer string
	if err := d.QueryRow(`
SELECT a.id, a.primary_source_kind, a.primary_source_ref, a.web_server
FROM assets a WHERE a.url=$1`, url).Scan(&assetID, &sourceKind, &sourceRef, &webServer); err != nil {
		t.Fatal(err)
	}
	if sourceKind != AssetSourceImport || sourceRef != fmt.Sprintf("scan_import:%d", item.ID) {
		t.Fatalf("asset source = %s %s", sourceKind, sourceRef)
	}
	if webServer != "nginx" {
		t.Fatalf("web_server = %q", webServer)
	}

	again, duplicate, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "httpx-jsonl", Filename: "httpx.jsonl",
		Content: body, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !duplicate || again.ID != item.ID {
		t.Fatalf("duplicate import = %+v duplicate=%v", again, duplicate)
	}
}

func TestImportScanOutputNucleiCandidateDoesNotCreateFinding(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("scan-import-nuclei-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM scan_imports WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	host := fmt.Sprintf("nuclei-%d.example", time.Now().UnixNano())
	defer d.Exec(`DELETE FROM assets WHERE domain=$1 OR root_domain=$1 OR url LIKE $2`, host, "https://"+host+"%")
	body := []byte(fmt.Sprintf(`{"template-id":"test-cve","info":{"name":"Test CVE","severity":"high"},"host":%q,"matched-at":%q}`+"\n", host, "https://"+host+"/x"))

	before := countRows(t, d, `SELECT count(*) FROM findings`)
	item, _, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "nuclei-jsonl", Filename: "nuclei.jsonl",
		Content: body, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.CandidatesCount != 1 {
		t.Fatalf("candidates = %d, want 1", item.CandidatesCount)
	}
	if after := countRows(t, d, `SELECT count(*) FROM findings`); after != before {
		t.Fatalf("findings changed from %d to %d", before, after)
	}
	var candidate bool
	if err := d.QueryRow(`SELECT is_candidate FROM scan_import_items WHERE import_id=$1 AND kind='candidate'`, item.ID).Scan(&candidate); err != nil {
		t.Fatal(err)
	}
	if !candidate {
		t.Fatal("candidate item was not marked")
	}
}

func TestImportScanOutputParseFailureIsRecorded(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("scan-import-fail-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM scan_imports WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	item, _, err := d.Scans().ImportScanOutput(ImportScanOutputReq{
		CompanyID: companyID, Format: "nmap-xml", Filename: "bad.xml",
		Content: []byte(`<not-nmap>`), CreatedBy: "test",
	})
	if !errors.Is(err, ErrScanImportParse) {
		t.Fatalf("error = %v", err)
	}
	if item == nil || item.Status != scanImportStatusFailed || item.Error != "scan_import_parse_failed" {
		t.Fatalf("failed import not recorded: %+v", item)
	}
	if strings.Contains(err.Error(), "<not-nmap>") {
		t.Fatalf("parse error leaked raw scanner output: %v", err)
	}
}

func countRows(t *testing.T, d *DB, query string) int {
	t.Helper()
	var n int
	if err := d.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
