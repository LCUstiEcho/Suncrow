package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

func TestParseFOFAHTTPHeader(t *testing.T) {
	for _, tc := range []struct {
		name         string
		raw          string
		wantStatus   int
		wantLength   int64
		wantNoStatus bool
		wantNoLength bool
	}{
		{name: "status and length", raw: "HTTP/1.1 200 OK\r\nContent-Length: 4321\r\n", wantStatus: 200, wantLength: 4321},
		{name: "lowercase length", raw: "HTTP/2 301\r\ncontent-length: 0\r\n", wantStatus: 301, wantLength: 0},
		{name: "no length", raw: "HTTP/1.1 404 Not Found\r\n", wantStatus: 404, wantNoLength: true},
		{name: "not a header", raw: "nginx\r\nContent-Length: 1\r\n", wantNoStatus: true},
		{name: "empty", raw: "  ", wantNoStatus: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, length := parseFOFAHTTPHeader(tc.raw)
			if tc.wantNoStatus {
				if status != nil || length != nil {
					t.Fatalf("status=%v length=%v, want no match", status, length)
				}
				return
			}
			if status == nil || *status != tc.wantStatus {
				t.Fatalf("status=%v, want %d", status, tc.wantStatus)
			}
			if tc.wantNoLength {
				if length != nil {
					t.Fatalf("length=%v, want nil", length)
				}
				return
			}
			if length == nil || *length != tc.wantLength {
				t.Fatalf("length=%v, want %d", length, tc.wantLength)
			}
		})
	}
}

func TestAssetSourceConfigRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.AssetSources()
	defer d.Exec(`DELETE FROM asset_source_configs WHERE source='fofa'`)

	cfg, err := store.SaveConfig(AssetSourceFOFAKey, AssetSourceConfigInput{
		Enabled: true, BaseURL: "https://fofa.info", Email: "ops@example.com",
		APIKey: "test-key", UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Exists || !cfg.Enabled || !cfg.Configured || cfg.Email != "ops@example.com" {
		t.Fatalf("config = %+v", cfg)
	}
	email, key, base, err := store.Credentials(AssetSourceFOFAKey)
	if err != nil {
		t.Fatal(err)
	}
	if email != "ops@example.com" || key != "test-key" || base != "https://fofa.info" {
		t.Fatalf("credentials = %q %q %q", email, key, base)
	}
	var raw string
	if err := d.QueryRow(`SELECT credential FROM asset_source_configs WHERE source='fofa'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !isSealed(colAssetSourceCredential, raw) || strings.Contains(raw, "test-key") {
		t.Fatalf("credential not sealed: %q", raw)
	}

	// Empty secret fields keep the current values.
	cfg, err = store.SaveConfig(AssetSourceFOFAKey, AssetSourceConfigInput{Enabled: false, BaseURL: "https://fofa.info"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || !cfg.Configured || cfg.Email != "ops@example.com" {
		t.Fatalf("config after preserve = %+v", cfg)
	}
	email, key, _, err = store.Credentials(AssetSourceFOFAKey)
	if err != nil || email != "ops@example.com" || key != "test-key" {
		t.Fatalf("preserved credentials = %q %q err=%v", email, key, err)
	}
}

func TestAssetSourceConfigKeyOnlyAndTestInfo(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.AssetSources()
	defer d.Exec(`DELETE FROM asset_source_configs WHERE source='fofa'`)

	cfg, err := store.SaveConfig(AssetSourceFOFAKey, AssetSourceConfigInput{
		Enabled: true, BaseURL: "https://fofa.info", APIKey: "key-only", UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Configured || cfg.Email != "" {
		t.Fatalf("key-only config = %+v", cfg)
	}
	if err := store.SetTestResult(AssetSourceFOFAKey, true, "", &fofa.Info{
		Username: "acme", FPoint: 20258, RemainAPIQuery: 9996, VIPLevel: 11,
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.GetConfig(AssetSourceFOFAKey)
	if err != nil {
		t.Fatal(err)
	}
	var info fofa.Info
	if err := json.Unmarshal(cfg.LastInfo, &info); err != nil {
		t.Fatalf("decode last_info: %v", err)
	}
	if info.Username != "acme" || info.FPoint != 20258 || info.RemainAPIQuery != 9996 {
		t.Fatalf("last_info = %+v", info)
	}
}

func TestAssetSourceQueryCRUD(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-query-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_queries WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	store := d.AssetSources()
	item, err := store.CreateQuery(AssetSourceQueryInput{
		CompanyID: companyID, Name: "nginx", Query: `app="nginx"`, Fields: "host,ip", PageSize: 50,
		CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.ID == 0 || item.CompanyID == nil || *item.CompanyID != companyID || item.Fields != "host,ip" {
		t.Fatalf("query = %+v", item)
	}
	list, err := store.ListQueries(companyID, 10)
	if err != nil || len(list) != 1 || list[0].ID != item.ID {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	updated, err := store.UpdateQuery(item.ID, AssetSourceQueryInput{
		CompanyID: companyID, Name: "nginx 2", Query: `app="nginx" && country="CN"`, PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "nginx 2" || updated.PageSize != 20 {
		t.Fatalf("updated = %+v", updated)
	}
	if err := store.DeleteQuery(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetQuery(item.ID); !errors.Is(err, ErrAssetSourceNotFound) {
		t.Fatalf("deleted query err = %v", err)
	}
}

func TestAssetSourceImportRun(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-import-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	seed := time.Now().UnixNano()
	root := fmt.Sprintf("fofa-%d.test", seed)
	host := "app." + root
	ip := fmt.Sprintf("10.%d.%d.%d", byte(seed>>16), byte(seed>>8), byte(seed))
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_runs WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM assets WHERE domain IN ($1,$4) OR root_domain IN ($1,$4) OR url LIKE $2 OR ip=$3`, host, "%"+host+"%", ip, root)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	store := d.AssetSources()
	run, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: `domain="` + host + `"`, Fields: []string{"host", "ip", "port", "protocol"},
		Full: true, Page: 1, Size: 10, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Full {
		t.Fatal("run did not persist the full-search flag")
	}
	observed := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := store.InsertRunItems(run.ID, []fofa.Item{{
		ExternalID: "fofa-test-1",
		Host:       "https://" + host,
		IP:         ip,
		Port:       443,
		Protocol:   "https",
		Title:      "Imported FOFA",
		Server:     "nginx",
		ObservedAt: &observed,
		Raw: map[string]string{
			"host": "https://" + host, "ip": ip, "port": "443",
			"protocol": "https", "title": "Imported FOFA", "server": "nginx",
			"link": "https://fofa.info/result?qbase64=x", "icp": "京ICP备1号",
			"header":         "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: 4321\r\n",
			"lastupdatetime": "2026-12-01 10:00:00",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(run.ID, 1, 1, 1, "fofa/run-test.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportRun(ImportAssetSourceRunReq{
		RunID: run.ID, CompanyID: companyID,
	}); err == nil {
		t.Fatal("import without authorization confirmation succeeded")
	}
	before := countRows(t, d, `SELECT count(*) FROM findings`)
	result, err := store.ImportRun(ImportAssetSourceRunReq{
		RunID: run.ID, CompanyID: companyID, ConfirmAuthorized: true, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Imported != 1 || len(result.AssetIDs) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if after := countRows(t, d, `SELECT count(*) FROM findings`); after != before {
		t.Fatalf("findings changed from %d to %d", before, after)
	}
	var (
		sourceKind, sourceRef, webServer, pageTitle, companySource string
		assetCompany                                               int64
		statusCode                                                 sql.NullInt64
		contentLength                                              sql.NullInt64
	)
	if err := d.QueryRow(`
SELECT primary_source_kind, primary_source_ref, web_server, page_title, company_id, company_source,
       status_code, content_length
FROM assets WHERE id=$1`, result.AssetIDs[0]).Scan(
		&sourceKind, &sourceRef, &webServer, &pageTitle, &assetCompany, &companySource,
		&statusCode, &contentLength,
	); err != nil {
		t.Fatal(err)
	}
	if sourceKind != AssetSourceFOFA || sourceRef != fmt.Sprintf("fofa:run:%d", run.ID) {
		t.Fatalf("source = %s %s", sourceKind, sourceRef)
	}
	if webServer != "nginx" || pageTitle != "Imported FOFA" || assetCompany != companyID || companySource != "explicit" {
		t.Fatalf("asset = web=%q title=%q company=%d source=%q", webServer, pageTitle, assetCompany, companySource)
	}
	if !statusCode.Valid || statusCode.Int64 != 200 || !contentLength.Valid || contentLength.Int64 != 4321 {
		t.Fatalf("FOFA header completion = status %v length %v", statusCode, contentLength)
	}
	for _, tc := range []struct {
		name  string
		query string
		arg   string
	}{
		{name: "subdomain", query: `SELECT company_id, company_source FROM assets WHERE type='subdomain' AND domain=$1`, arg: host},
		{name: "root", query: `SELECT company_id, company_source FROM assets WHERE type='root_domain' AND domain=$1`, arg: root},
		{name: "ip", query: `SELECT company_id, company_source FROM assets WHERE type='ip' AND ip=$1`, arg: ip},
	} {
		var derivedCompany int64
		var derivedSource string
		if err := d.QueryRow(tc.query, tc.arg).Scan(&derivedCompany, &derivedSource); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if derivedCompany != companyID || derivedSource != "explicit" {
			t.Fatalf("%s company=%d source=%q", tc.name, derivedCompany, derivedSource)
		}
	}
	var metadata []byte
	var observedAt string
	if err := d.QueryRow(`
SELECT metadata::text, COALESCE(source_observed_at::text,'')
FROM asset_provenance WHERE asset_id=$1 AND source_kind='fofa' ORDER BY id DESC LIMIT 1`,
		result.AssetIDs[0]).Scan(&metadata, &observedAt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(metadata), "https://fofa.info/result") || !strings.Contains(observedAt, "2026-12-01") {
		t.Fatalf("provenance metadata=%s observed=%s", metadata, observedAt)
	}
	item, total, err := store.ListRunItems(run.ID, 10, 0)
	if err != nil || total != 1 || len(item) != 1 || !item[0].Imported || item[0].AssetID == nil {
		t.Fatalf("run items = %+v total=%d err=%v", item, total, err)
	}
	if result.Run == nil || result.Run.Status != "imported" || result.Run.ImportedCount != 1 {
		t.Fatalf("run after import = %+v", result.Run)
	}

	badScope, _ := json.Marshal(map[string]any{"root_domains": []string{"not-imported.example"}})
	if _, err := d.Scans().CreateScanJob(CreateScanJobReq{
		CompanyID: companyID, Name: "fofa bad scope", TargetSource: "fofa",
		Scope: badScope, TargetSourceRef: json.RawMessage(fmt.Sprintf(`{"run_id":%d}`, run.ID)),
	}); err == nil {
		t.Fatal("FOFA job accepted a target that was not imported from the run")
	}
	if _, err := d.Scans().CreateScanJob(CreateScanJobReq{
		CompanyID: companyID, Name: "fofa missing ref", TargetSource: "fofa",
		Scope: json.RawMessage(fmt.Sprintf(`{"urls":["https://%s"]}`, host)),
	}); err == nil {
		t.Fatal("FOFA job accepted a missing run reference")
	}
	goodScope, _ := json.Marshal(map[string]any{"urls": []string{"https://" + host}})
	if err := d.Scans().EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	job, err := d.Scans().CreateScanJob(CreateScanJobReq{
		CompanyID: companyID, Name: "fofa imported scan", TargetSource: "fofa",
		Scope: goodScope, TargetSourceRef: json.RawMessage(fmt.Sprintf(`{"run_id":%d}`, run.ID)),
	})
	if err != nil {
		t.Fatalf("create FOFA scan job: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if job.TargetSource != "fofa" {
		t.Fatalf("job target source = %q", job.TargetSource)
	}
}

func TestAssetSourceImportCountsAreCumulative(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-cumulative-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("fofa-cumulative-%d", time.Now().UnixNano())
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_runs WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM assets WHERE domain LIKE $1 OR root_domain LIKE $1 OR url LIKE $2`, prefix+"%", "%"+prefix+"%")
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	store := d.AssetSources()
	run, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: `domain="` + prefix + `.example"`,
		Fields: []string{"host", "ip", "port", "protocol"}, Page: 1, Size: 10, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertRunItems(run.ID, []fofa.Item{
		{
			ExternalID: "cumulative-1", Host: prefix + "-one.example", IP: "203.0.113.21",
			Protocol: "http", Raw: map[string]string{"host": prefix + "-one.example"},
		},
		{
			ExternalID: "cumulative-2", Host: prefix + "-two.example", IP: "203.0.113.22",
			Protocol: "http", Raw: map[string]string{"host": prefix + "-two.example"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(run.ID, 2, 2, 1, ""); err != nil {
		t.Fatal(err)
	}
	first, err := store.ImportRun(ImportAssetSourceRunReq{
		RunID: run.ID, CompanyID: companyID, ExternalIDs: []string{"cumulative-1"}, ConfirmAuthorized: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Imported != 1 || first.Run.ImportedCount != 1 || first.Run.Status != "partial" {
		t.Fatalf("first import = %+v run=%+v", first, first.Run)
	}
	second, err := store.ImportRun(ImportAssetSourceRunReq{
		RunID: run.ID, CompanyID: companyID, ExternalIDs: []string{"cumulative-2"}, ConfirmAuthorized: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Imported != 1 || second.Run.ImportedCount != 2 || second.Run.Status != "imported" {
		t.Fatalf("second import = %+v run=%+v", second, second.Run)
	}
	items, total, err := store.ListRunItems(run.ID, 10, 0)
	if err != nil || total != 2 {
		t.Fatalf("run items total=%d err=%v", total, err)
	}
	for _, item := range items {
		if !item.Imported || item.AssetID == nil {
			t.Fatalf("item not imported: %+v", item)
		}
	}
}

func TestAssetSourceDeleteRunKeepsImportedAssets(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-delete-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("fofa-delete-%d", time.Now().UnixNano())
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_runs WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM assets WHERE domain LIKE $1 OR root_domain LIKE $1 OR url LIKE $2`, prefix+"%", "%"+prefix+"%")
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	store := d.AssetSources()
	run, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: `domain="` + prefix + `.example"`,
		Fields: []string{"host", "ip", "port", "protocol"}, Page: 1, Size: 10, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	host := prefix + "-keep.example"
	if err := store.InsertRunItems(run.ID, []fofa.Item{{
		ExternalID: "delete-1", Host: host, IP: "203.0.113.31", Protocol: "http",
		Raw: map[string]string{"host": host},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(run.ID, 1, 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	result, err := store.ImportRun(ImportAssetSourceRunReq{
		RunID: run.ID, CompanyID: companyID, ConfirmAuthorized: true, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Imported != 1 {
		t.Fatalf("import = %+v", result)
	}

	if err := store.DeleteRun(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetRun(run.ID); !errors.Is(err, ErrAssetSourceNotFound) {
		t.Fatalf("run still readable after delete: %v", err)
	}
	if n := countRows(t, d, fmt.Sprintf(`SELECT count(*) FROM asset_source_run_items WHERE run_id=%d`, run.ID)); n != 0 {
		t.Fatalf("run items left behind: %d", n)
	}
	var kept int
	if err := d.QueryRow(`SELECT count(*) FROM assets WHERE id=$1`, result.AssetIDs[0]).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatal("imported asset was removed with the preview batch")
	}
	if err := store.DeleteRun(run.ID); !errors.Is(err, ErrAssetSourceNotFound) {
		t.Fatalf("second delete = %v", err)
	}

	second, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: `domain="` + prefix + `.example"`,
		Fields: []string{"host"}, Page: 1, Size: 10, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.DeleteRuns(companyID)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteRuns removed %d rows, want 1", deleted)
	}
	if _, err := store.GetRun(second.ID); !errors.Is(err, ErrAssetSourceNotFound) {
		t.Fatalf("clear history left a run behind: %v", err)
	}
}
