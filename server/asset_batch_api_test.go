package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/xuri/excelize/v2"
)

type batchHTTPResult struct {
	Results []struct {
		RefID            int64  `json:"ref_id"`
		AssetID          int64  `json:"asset_id"`
		OK               bool   `json:"ok"`
		DroppedRelations int64  `json:"dropped_relations"`
		ErrorCode        string `json:"error_code"`
	} `json:"results"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

func decodeBatchResponse(t *testing.T, rec *httptest.ResponseRecorder) batchHTTPResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out batchHTTPResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode batch response: %v body=%s", err, rec.Body.String())
	}
	return out
}

func TestAssetBatchAndExportRoutesResolve(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	for _, tc := range []struct {
		method  string
		path    string
		pattern string
	}{
		{http.MethodGet, "/api/asset-planes/intranet/items/export", "GET /api/asset-planes/{plane}/items/export"},
		{http.MethodGet, "/api/asset-planes/intranet/items/42", "GET /api/asset-planes/{plane}/items/{refId}"},
		{http.MethodPost, "/api/asset-planes/cloud/items/batch/owner", "POST /api/asset-planes/{plane}/items/batch/owner"},
		{http.MethodPost, "/api/asset-planes/cloud/items/batch/tags", "POST /api/asset-planes/{plane}/items/batch/tags"},
		{http.MethodPost, "/api/assets/batch/owner", "POST /api/assets/batch/owner"},
		{http.MethodPost, "/api/assets/batch/tags", "POST /api/assets/batch/tags"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if _, pattern := mux.Handler(req); pattern != tc.pattern {
			t.Errorf("%s %s matched %q, want %q", tc.method, tc.path, pattern, tc.pattern)
		}
	}
}

func TestBatchTagsAndOwnerHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	marker := fmt.Sprintf("batch-%d", time.Now().UnixNano())
	cs := m.pg.Companies()
	targetCompany, _, err := cs.UpsertCompany(marker+"-target", "")
	if err != nil {
		t.Fatal(err)
	}
	sourceCompany, _, err := cs.UpsertCompany(marker+"-source", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, id := range []int64{targetCompany, sourceCompany} {
			_, _ = cs.DeleteCompanyWithAssets(id, true)
		}
	})
	store := m.pg.AssetPlanes()
	targetScope, err := store.ResolveOwnerScope("", targetCompany, false)
	if err != nil {
		t.Fatal(err)
	}
	sourceScope, err := store.ResolveOwnerScope("", sourceCompany, false)
	if err != nil {
		t.Fatal(err)
	}

	createAsset := func(suffix string, companyID *int64) int64 {
		t.Helper()
		var id int64
		domain := marker + "-" + suffix + ".example.test"
		if err := m.pg.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_id, company_source) VALUES ('subdomain',$1,$2,$3,'explicit') RETURNING id`,
			domain, domain, companyID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM assets WHERE id=$1`, id) })
		return id
	}
	assetA := createAsset("a", &sourceCompany)
	assetB := createAsset("b", &sourceCompany)
	unassignedAsset := createAsset("c", nil)

	post := func(method, target, body string, path map[string]string, handler http.HandlerFunc) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		for key, value := range path {
			req.SetPathValue(key, value)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	// --- external batch tags ---
	rec := post(http.MethodPost, "/api/assets/batch/tags",
		fmt.Sprintf(`{"asset_ids":[%d,%d,999999999],"add":["Web"," web "],"remove":[]}`, assetA, assetB),
		nil, s.updateAssetTagsBatch)
	out := decodeBatchResponse(t, rec)
	if out.Succeeded != 2 || out.Failed != 1 {
		t.Fatalf("tags batch = %+v", out)
	}
	if !out.Results[2].OK && out.Results[2].ErrorCode != "not_found" {
		t.Fatalf("missing asset result = %+v", out.Results[2])
	}
	items, err := m.pg.Assets().GetByIDs([]int64{assetA})
	if err != nil || len(items) != 1 || len(items[0].Tags) != 1 || items[0].Tags[0] != "Web" {
		t.Fatalf("asset tags after batch = %+v, %v", items, err)
	}
	if rec := post(http.MethodPost, "/api/assets/batch/tags",
		fmt.Sprintf(`{"asset_ids":[%d],"add":["%s"],"remove":[]}`, assetA, strings.Repeat("x", 33)),
		nil, s.updateAssetTagsBatch); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_tags") {
		t.Fatalf("over-long add tag status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(http.MethodPost, "/api/assets/batch/tags", `{"asset_ids":[],"add":["web"]}`, nil, s.updateAssetTagsBatch); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty ids status=%d", rec.Code)
	}
	rec = post(http.MethodPost, "/api/assets/batch/tags",
		fmt.Sprintf(`{"asset_ids":[%d],"add":[],"remove":["web"]}`, assetA),
		nil, s.updateAssetTagsBatch)
	out = decodeBatchResponse(t, rec)
	if out.Succeeded != 1 || out.Failed != 0 {
		t.Fatalf("remove tags batch = %+v", out)
	}
	items, err = m.pg.Assets().GetByIDs([]int64{assetA})
	if err != nil || len(items) != 1 || len(items[0].Tags) != 0 {
		t.Fatalf("asset tags after remove = %+v, %v", items, err)
	}
	forbiddenReq := httptest.NewRequest(http.MethodPost, "/api/assets/batch/tags",
		strings.NewReader(fmt.Sprintf(`{"asset_ids":[%d],"add":["web"]}`, assetA)))
	forbiddenReq = withPrincipal(forbiddenReq, &Principal{User: &db.User{Role: "guest"}})
	forbiddenRec := httptest.NewRecorder()
	s.updateAssetTagsBatch(forbiddenRec, forbiddenReq)
	out = decodeBatchResponse(t, forbiddenRec)
	if out.Succeeded != 0 || out.Failed != 1 || out.Results[0].ErrorCode != "forbidden" {
		t.Fatalf("forbidden tags batch = %+v", out)
	}
	tooManyIDs := make([]string, 101)
	for i := range tooManyIDs {
		tooManyIDs[i] = fmt.Sprint(i + 1)
	}
	if rec := post(http.MethodPost, "/api/assets/batch/tags",
		fmt.Sprintf(`{"asset_ids":[%s],"add":["web"]}`, strings.Join(tooManyIDs, ",")),
		nil, s.updateAssetTagsBatch); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too_many_items") {
		t.Fatalf("too many ids status=%d body=%s", rec.Code, rec.Body.String())
	}

	// --- external batch owner ---
	rec = post(http.MethodPost, "/api/assets/batch/owner",
		fmt.Sprintf(`{"asset_ids":[%d,%d,999999999],"company_id":%d,"reason":"cleanup"}`, assetA, unassignedAsset, targetCompany),
		nil, s.batchReassignExternalOwner)
	out = decodeBatchResponse(t, rec)
	if out.Succeeded != 1 || out.Failed != 2 {
		t.Fatalf("owner batch = %+v", out)
	}
	if !out.Results[0].OK {
		t.Fatalf("assetA owner result = %+v", out.Results[0])
	}
	if out.Results[1].ErrorCode != "forbidden" {
		t.Fatalf("unassigned asset result = %+v, want forbidden", out.Results[1])
	}
	if out.Results[2].ErrorCode != "not_found" {
		t.Fatalf("missing asset owner result = %+v, want not_found", out.Results[2])
	}
	var owner int64
	var source string
	if err := m.pg.QueryRow(`SELECT company_id, company_source FROM assets WHERE id=$1`, assetA).Scan(&owner, &source); err != nil {
		t.Fatal(err)
	}
	if owner != targetCompany || source != "explicit" {
		t.Fatalf("assetA owner = %d/%s, want %d/explicit", owner, source, targetCompany)
	}
	var refScope int64
	if err := m.pg.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetA).Scan(&refScope); err != nil {
		t.Fatal(err)
	}
	if refScope != targetScope.ID {
		t.Fatalf("assetA ref scope = %d, want %d", refScope, targetScope.ID)
	}
	if rec := post(http.MethodPost, "/api/assets/batch/owner",
		fmt.Sprintf(`{"asset_ids":[%d],"company_id":%d,"reason":" "}`, assetA, targetCompany),
		nil, s.batchReassignExternalOwner); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "reason_required") {
		t.Fatalf("missing reason status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(http.MethodPost, "/api/assets/batch/owner",
		fmt.Sprintf(`{"asset_ids":[%d],"company_id":999999999,"reason":"cleanup"}`, assetA),
		nil, s.batchReassignExternalOwner); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_target") {
		t.Fatalf("unknown company status=%d body=%s", rec.Code, rec.Body.String())
	}

	// --- intranet/cloud batch tags and owner ---
	createHost := func(scope db.AssetOwnerScope, key string) int64 {
		t.Helper()
		var ref int64
		if err := m.pg.QueryRow(`INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name) VALUES ($1,'intranet','host',$2,$2) RETURNING id`,
			scope.ID, key).Scan(&ref); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, ref); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state) VALUES ($1,$2,$3,$4,'workgroup')`,
			ref, scope.ID, key, "HOST-"+key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM asset_refs WHERE id=$1`, ref) })
		return ref
	}
	sourceHostKey := marker + "-host-src"
	sourceHostRef := createHost(sourceScope, sourceHostKey)
	targetHostKey := marker + "-conflict"
	targetHostRef := createHost(targetScope, targetHostKey)
	conflictSourceRef := createHost(sourceScope, targetHostKey)

	tagsURL := fmt.Sprintf("/api/asset-planes/intranet/items/batch/tags?company_id=%d", sourceCompany)
	rec = post(http.MethodPost, tagsURL,
		fmt.Sprintf(`{"ref_ids":[%d,999999999],"add":["crown"],"remove":[]}`, sourceHostRef),
		map[string]string{"plane": "intranet"}, s.updateAssetPlaneTagsBatch)
	out = decodeBatchResponse(t, rec)
	if out.Succeeded != 1 || out.Failed != 1 || out.Results[1].ErrorCode != "not_found" {
		t.Fatalf("plane tags batch = %+v", out)
	}
	list, err := store.ListItems(db.AssetPlaneFilter{Plane: db.AssetPlaneIntranet, Owner: sourceScope, Tag: "crown"})
	if err != nil || list.Total != 1 || list.Items[0].RefID != sourceHostRef || len(list.Items[0].Tags) != 1 {
		t.Fatalf("plane tag list = %+v, %v", list, err)
	}
	if rec := post(http.MethodPost, "/api/asset-planes/intranet/items/batch/tags?company_id="+fmt.Sprint(sourceCompany),
		`{"ref_ids":[],"add":["crown"]}`, map[string]string{"plane": "intranet"}, s.updateAssetPlaneTagsBatch); rec.Code != http.StatusBadRequest {
		t.Fatalf("plane tags empty ids status=%d", rec.Code)
	}
	ownerURL := fmt.Sprintf("/api/asset-planes/intranet/items/batch/owner?company_id=%d", sourceCompany)
	rec = post(http.MethodPost, ownerURL,
		fmt.Sprintf(`{"ref_ids":[%d,%d,999999999],"company_id":%d}`, sourceHostRef, conflictSourceRef, targetCompany),
		map[string]string{"plane": "intranet"}, s.batchReassignAssetPlaneOwner)
	out = decodeBatchResponse(t, rec)
	if out.Succeeded != 1 || out.Failed != 2 {
		t.Fatalf("plane owner batch = %+v", out)
	}
	if out.Results[1].ErrorCode != "conflict" {
		t.Fatalf("conflict result = %+v", out.Results[1])
	}
	if out.Results[2].ErrorCode != "not_found" {
		t.Fatalf("missing ref result = %+v", out.Results[2])
	}
	var movedScope int64
	if err := m.pg.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE id=$1`, sourceHostRef).Scan(&movedScope); err != nil {
		t.Fatal(err)
	}
	if movedScope != targetScope.ID {
		t.Fatalf("host ref scope = %d, want %d", movedScope, targetScope.ID)
	}
	_ = targetHostRef
	if rec := post(http.MethodPost, ownerURL,
		fmt.Sprintf(`{"ref_ids":[%d],"company_id":999999999}`, sourceHostRef),
		map[string]string{"plane": "intranet"}, s.batchReassignAssetPlaneOwner); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_target") {
		t.Fatalf("invalid target status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAssetPlaneListTagAndExportHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	marker := fmt.Sprintf("plane-export-%d", time.Now().UnixNano())
	cs := m.pg.Companies()
	companyID, _, err := cs.UpsertCompany(marker, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = cs.DeleteCompanyWithAssets(companyID, true) })
	store := m.pg.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var hostRef int64
	if err := m.pg.QueryRow(`INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name, tags) VALUES ($1,'intranet','host',$2,$2,'{export}') RETURNING id`,
		scope.ID, marker+"-host").Scan(&hostRef); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, hostRef); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, fqdn, operating_system, join_state, ip_addresses) VALUES ($1,$2,$3,'EXPORT-HOST',$4,'Windows Server 2022','workgroup',$5::text[])`,
		hostRef, scope.ID, marker+"-host", "export-host.corp.test", `{10.93.0.9}`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM asset_refs WHERE id=$1`, hostRef) })

	call := func(target string, handler http.HandlerFunc) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.SetPathValue("plane", "intranet")
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}
	base := fmt.Sprintf("/api/asset-planes/intranet/items?company_id=%d&type=host", companyID)
	rec := call(base+"&tag=export", s.listAssetPlaneItems)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "EXPORT-HOST") {
		t.Fatalf("list tag status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"key":"tag"`) {
		t.Fatalf("list facets missing tag group: %s", rec.Body.String())
	}
	if rec := call(base+"&tag="+strings.Repeat("z", 33), s.listAssetPlaneItems); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_tag") {
		t.Fatalf("list long tag status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(base+"&tag=absent", s.listAssetPlaneItems); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "EXPORT-HOST") {
		t.Fatalf("list absent tag status=%d body=%s", rec.Code, rec.Body.String())
	}

	exportBase := func(format string) string {
		return fmt.Sprintf("/api/asset-planes/intranet/items/export?company_id=%d&type=host&format=%s", companyID, format)
	}
	rec = call(exportBase("csv"), s.exportAssetPlaneItems)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("csv export status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
	csvBody := rec.Body.String()
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(csvBody, "\uFEFF")))
	header, err := reader.Read()
	if err != nil {
		t.Fatalf("read csv header: %v body=%s", err, csvBody)
	}
	columns := planeExportColumns()
	wantHeader := make([]string, len(columns))
	for i, column := range columns {
		wantHeader[i] = column.Name
	}
	if !slices.Equal(header, wantHeader) {
		t.Fatalf("csv export header = %v, want %v", header, wantHeader)
	}
	if !strings.Contains(csvBody, "EXPORT-HOST") || !strings.Contains(csvBody, "Windows Server 2022") || !strings.Contains(csvBody, "export") {
		t.Fatalf("csv export body = %s", csvBody)
	}
	rec = call(exportBase("json"), s.exportAssetPlaneItems)
	if rec.Code != http.StatusOK {
		t.Fatalf("json export status=%d body=%s", rec.Code, rec.Body.String())
	}
	var records []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &records); err != nil {
		t.Fatalf("json export decode: %v body=%s", err, rec.Body.String())
	}
	if len(records) != 1 || records[0]["name"] != "export-host.corp.test" || records[0]["hostname"] != "EXPORT-HOST" || records[0]["operating_system"] != "Windows Server 2022" {
		t.Fatalf("json export records = %+v", records)
	}
	rec = call(exportBase("xlsx"), s.exportAssetPlaneItems)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "spreadsheetml") || rec.Body.Len() < 100 {
		t.Fatalf("xlsx export status=%d headers=%v len=%d", rec.Code, rec.Header(), rec.Body.Len())
	}
	allSheetsRec := call(fmt.Sprintf("/api/asset-planes/intranet/items/export?company_id=%d&format=xlsx", companyID), s.exportAssetPlaneItems)
	if allSheetsRec.Code != http.StatusOK {
		t.Fatalf("multi-sheet xlsx export status=%d body=%s", allSheetsRec.Code, allSheetsRec.Body.String())
	}
	if cd := allSheetsRec.Header().Get("Content-Disposition"); !strings.Contains(cd, marker) || !strings.Contains(cd, ".xlsx") {
		t.Fatalf("multi-sheet xlsx content-disposition = %q, want company %q", cd, marker)
	}
	workbook, err := excelize.OpenReader(bytes.NewReader(allSheetsRec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open multi-sheet xlsx: %v", err)
	}
	defer workbook.Close()
	sheetNames := workbook.GetSheetList()
	if !slices.Contains(sheetNames, "Summary") {
		t.Fatalf("xlsx sheets missing Summary: %v", sheetNames)
	}
	width, err := workbook.GetColWidth("host", "C")
	if err != nil || width < 30 {
		t.Fatalf("host column C width = %v, err = %v", width, err)
	}
	for _, kind := range db.AssetPlaneKinds(db.AssetPlaneIntranet) {
		if !slices.Contains(sheetNames, kind) {
			t.Errorf("xlsx sheets missing kind %q: %v", kind, sheetNames)
		}
	}
	if rec := call(fmt.Sprintf("/api/asset-planes/intranet/items/export?company_id=%d&format=xml", companyID), s.exportAssetPlaneItems); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad format status=%d", rec.Code)
	}
	if rec := call(fmt.Sprintf("/api/asset-planes/intranet/items/export?company_id=%d&type=aad_tenant&format=csv", companyID), s.exportAssetPlaneItems); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_type") {
		t.Fatalf("cross-plane type csv status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(fmt.Sprintf("/api/asset-planes/intranet/items/export?company_id=%d&type=aad_tenant&format=xlsx", companyID), s.exportAssetPlaneItems); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_type") {
		t.Fatalf("cross-plane type xlsx status=%d body=%s", rec.Code, rec.Body.String())
	}
}
