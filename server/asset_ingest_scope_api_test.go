package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetIngestScopeAPI(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	stamp := time.Now().UnixNano()
	companyA, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Ingest API Scope A %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyA, true) })
	companyB, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Ingest API Scope B %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyB, true) })
	store := d.AssetPlanes()
	scopeA, err := store.ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	scopeB, err := store.ResolveOwnerScope("", companyB, false)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}

	insertBatch := func(scopeID int64, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_ingest_batches(owner_scope_id, plane, source_kind, source_id, mode, payload_sha256, status)
VALUES ($1,'external','agent',$2,'observation',$3,'completed') RETURNING id`,
			scopeID, fmt.Sprintf("api-scope-%d-%s", stamp, key), fmt.Sprintf("hash-%d-%s", stamp, key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	batchA := insertBatch(scopeA.ID, "a")
	batchB := insertBatch(scopeB.ID, "b")
	batchU := insertBatch(unassigned.ID, "u")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_ingest_batches WHERE id = ANY($1::bigint[])`, []int64{batchA, batchB, batchU})
	})
	insertCandidate := func(scopeID int64, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_candidates(owner_scope_id, plane, kind, candidate_key, source_kind, source_id)
VALUES ($1,'external','subdomain',$2,'agent',$3) RETURNING id`,
			scopeID, fmt.Sprintf("api-cand-%d-%s", stamp, key), fmt.Sprintf("api-cand-source-%s", key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	candA := insertCandidate(scopeA.ID, "a")
	candB := insertCandidate(scopeB.ID, "b")
	candU := insertCandidate(unassigned.ID, "u")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_candidates WHERE id = ANY($1::bigint[])`, []int64{candA, candB, candU})
	})
	insertImport := func(companyID int64, key string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO scan_imports(company_id, task_id, source_kind, format, filename, content_type, size_bytes, sha256, status, created_by, asset_plane)
VALUES (NULLIF($1,0), NULL, 'import', 'nmap-xml', $2, 'application/xml', 1, $3, 'completed', 'tester', 'external')
RETURNING id`,
			companyID, fmt.Sprintf("scope-api-%d-%s.xml", stamp, key), fmt.Sprintf("scope-api-sha-%d-%s", stamp, key)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	importCompany := insertImport(companyA, "company")
	importUnassigned := insertImport(0, "unassigned")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_imports WHERE id = ANY($1::bigint[])`, []int64{importCompany, importUnassigned})
	})

	s := &Server{m: &Manager{pg: d, assets: d.Assets()}, jwtKey: []byte("asset-ingest-scope-api-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, path := range []string{
		"/api/asset-planes/external/ingest/batches?company_id=abc",
		fmt.Sprintf("/api/asset-planes/external/ingest/batches?owner_scope=all&company_id=%d", companyA),
		"/api/asset-planes/external/ingest/batches?unassigned=maybe",
		"/api/asset-planes/external/ingest/batches?limit=abc",
		"/api/asset-planes/external/ingest/batches?offset=-1",
		fmt.Sprintf("/api/asset-planes/external/candidates?owner_scope=company:%d&unassigned=1", companyA),
		fmt.Sprintf("/api/scan/imports?company_id=%d&unassigned=1", companyA),
		"/api/scan/imports?unassigned=maybe",
		"/api/scan/imports?limit=abc",
	} {
		rec := do(http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s, want 400", path, rec.Code, rec.Body.String())
		}
	}

	decode := func(rec *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
		return out
	}
	idSet := func(items []any) map[int64]bool {
		out := map[int64]bool{}
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				if id, ok := m["id"].(float64); ok {
					out[int64(id)] = true
				}
			}
		}
		return out
	}

	rec := do(http.MethodGet, "/api/asset-planes/external/ingest/batches?limit=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("all-company batches status=%d body=%s", rec.Code, rec.Body.String())
	}
	batches, _ := decode(rec)["batches"].([]any)
	seen := idSet(batches)
	if !seen[batchA] || !seen[batchB] || seen[batchU] {
		t.Fatalf("all-company API batches include wrong rows: A=%v B=%v U=%v", seen[batchA], seen[batchB], seen[batchU])
	}

	rec = do(http.MethodGet, "/api/asset-planes/external/ingest/batches?unassigned=1&limit=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("unassigned batches status=%d body=%s", rec.Code, rec.Body.String())
	}
	seen = idSet(decode(rec)["batches"].([]any))
	if !seen[batchU] || seen[batchA] || seen[batchB] {
		t.Fatalf("unassigned API batches include wrong rows: A=%v B=%v U=%v", seen[batchA], seen[batchB], seen[batchU])
	}

	rec = do(http.MethodGet, fmt.Sprintf("/api/asset-planes/external/ingest/batches/%d", batchA), "")
	if rec.Code != http.StatusUnprocessableEntity || decode(rec)["error"] != "owner_company_required" {
		t.Fatalf("batch detail without concrete scope: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, fmt.Sprintf("/api/asset-planes/external/ingest/batches/%d?company_id=%d", batchA, companyA), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("batch detail with company: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, fmt.Sprintf("/api/asset-planes/external/ingest/batches/%d?unassigned=1", batchU), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("batch detail for unassigned: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/asset-planes/external/ingest/snapshots/1/finalize", "{}")
	if rec.Code != http.StatusUnprocessableEntity || decode(rec)["error"] != "owner_company_required" {
		t.Fatalf("snapshot finalize without concrete scope: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/asset-planes/external/ingest?owner_scope=all", `{"items":[]}`)
	if rec.Code != http.StatusUnprocessableEntity || decode(rec)["error"] != "owner_company_required" {
		t.Fatalf("ingest with all-companies scope: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/asset-planes/intranet/ingest?unassigned=1", `{"items":[]}`)
	if rec.Code != http.StatusBadRequest || decode(rec)["error"] != "owner_company_required" {
		t.Fatalf("intranet ingest into unassigned: status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = do(http.MethodGet, "/api/asset-planes/external/candidates?limit=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("all-company candidates status=%d body=%s", rec.Code, rec.Body.String())
	}
	seen = idSet(decode(rec)["candidates"].([]any))
	if !seen[candA] || !seen[candB] || seen[candU] {
		t.Fatalf("all-company API candidates include wrong rows: A=%v B=%v U=%v", seen[candA], seen[candB], seen[candU])
	}

	rec = do(http.MethodGet, "/api/scan/imports?limit=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scan imports default list status=%d body=%s", rec.Code, rec.Body.String())
	}
	seen = idSet(decode(rec)["imports"].([]any))
	if !seen[importCompany] || seen[importUnassigned] {
		t.Fatalf("scan imports default list include wrong rows: company=%v unassigned=%v", seen[importCompany], seen[importUnassigned])
	}
	rec = do(http.MethodGet, "/api/scan/imports?unassigned=1&limit=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scan imports unassigned list status=%d body=%s", rec.Code, rec.Body.String())
	}
	seen = idSet(decode(rec)["imports"].([]any))
	if !seen[importUnassigned] || seen[importCompany] {
		t.Fatalf("scan imports unassigned list include wrong rows: company=%v unassigned=%v", seen[importCompany], seen[importUnassigned])
	}
}
