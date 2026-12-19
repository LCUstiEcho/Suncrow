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

func TestAssetArchiveAndSuggestionRoutesResolve(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	for _, tc := range []struct {
		method  string
		path    string
		pattern string
	}{
		{http.MethodPatch, "/api/asset-planes/intranet/items/9/archive", "PATCH /api/asset-planes/{plane}/items/{refId}/archive"},
		{http.MethodPost, "/api/asset-planes/cloud/items/batch/archive", "POST /api/asset-planes/{plane}/items/batch/archive"},
		{http.MethodGet, "/api/asset-planes/intranet/owner-suggestions", "GET /api/asset-planes/{plane}/owner-suggestions"},
		{http.MethodGet, "/api/asset-planes/cloud/archive-suggestions", "GET /api/asset-planes/{plane}/archive-suggestions"},
		{http.MethodGet, "/api/assets/owner-suggestions", "GET /api/assets/owner-suggestions"},
		{http.MethodGet, "/api/assets/archive-suggestions", "GET /api/assets/archive-suggestions"},
		{http.MethodPost, "/api/assets/batch/archive", "POST /api/assets/batch/archive"},
		{http.MethodPatch, "/api/assets/9/archive", "PATCH /api/assets/{id}/archive"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if _, pattern := mux.Handler(req); pattern != tc.pattern {
			t.Fatalf("%s %s matched %q, want %q", tc.method, tc.path, pattern, tc.pattern)
		}
	}
}

func TestAssetArchiveAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	store := m.pg.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("archive-api-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	insertHost := func(key string) int64 {
		t.Helper()
		var refID int64
		if err := m.pg.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1, 'intranet', 'host', $2, $2) RETURNING id`, scope.ID, key).Scan(&refID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,$3,'workgroup')`, refID, scope.ID, key); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	refA := insertHost(fmt.Sprintf("archive-api-a-%d", stamp))
	refB := insertHost(fmt.Sprintf("archive-api-b-%d", stamp))

	call := func(handler http.HandlerFunc, method, target, body string, path map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		for key, value := range path {
			req.SetPathValue(key, value)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}
	archivePath := map[string]string{"plane": "intranet", "refId": fmt.Sprint(refA)}

	// Reason is required when archiving.
	rec := call(s.archiveAssetPlaneItem, http.MethodPatch,
		fmt.Sprintf("/api/asset-planes/intranet/items/%d/archive?company_id=%d", refA, companyID),
		`{"archived":true}`, archivePath)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "reason_required") {
		t.Fatalf("missing archive reason status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Missing archived flag is rejected.
	rec = call(s.archiveAssetPlaneItem, http.MethodPatch,
		fmt.Sprintf("/api/asset-planes/intranet/items/%d/archive?company_id=%d", refA, companyID),
		`{"reason":"x"}`, archivePath)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_archived") {
		t.Fatalf("missing archived flag status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Archive succeeds and returns the detail with archive info.
	rec = call(s.archiveAssetPlaneItem, http.MethodPatch,
		fmt.Sprintf("/api/asset-planes/intranet/items/%d/archive?company_id=%d", refA, companyID),
		`{"archived":true,"reason":"cleanup"}`, archivePath)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail db.AssetPlaneDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Item.ArchivedAt == nil || detail.Item.ArchiveReason != "cleanup" {
		t.Fatalf("archive detail = %+v", detail.Item)
	}
	// Default list excludes it; archived=true returns only it.
	listReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/intranet/items?company_id=%d", companyID), nil)
	listReq.SetPathValue("plane", "intranet")
	listRec := httptest.NewRecorder()
	s.listAssetPlaneItems(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var list db.AssetPlaneList
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || list.Items[0].RefID != refB {
		t.Fatalf("default list total=%d items=%+v, want only %d", list.Total, list.Items, refB)
	}
	archReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/intranet/items?company_id=%d&archived=true", companyID), nil)
	archReq.SetPathValue("plane", "intranet")
	archRec := httptest.NewRecorder()
	s.listAssetPlaneItems(archRec, archReq)
	var archList db.AssetPlaneList
	if err := json.Unmarshal(archRec.Body.Bytes(), &archList); err != nil {
		t.Fatal(err)
	}
	if archList.Total != 1 || archList.Items[0].RefID != refA {
		t.Fatalf("archived list total=%d items=%+v, want only %d", archList.Total, archList.Items, refA)
	}
	badReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/intranet/items?company_id=%d&archived=maybe", companyID), nil)
	badReq.SetPathValue("plane", "intranet")
	badRec := httptest.NewRecorder()
	s.listAssetPlaneItems(badRec, badReq)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), "invalid_archived") {
		t.Fatalf("invalid archived status=%d body=%s", badRec.Code, badRec.Body.String())
	}

	// Batch restore reports partial results honestly.
	batchBody := fmt.Sprintf(`{"ref_ids":[%d,%d,999999999],"archived":false}`, refA, refB)
	rec = call(s.batchArchiveAssetPlaneItems, http.MethodPost,
		fmt.Sprintf("/api/asset-planes/intranet/items/batch/archive?company_id=%d", companyID),
		batchBody, map[string]string{"plane": "intranet"})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	var batch struct {
		Results   []assetBatchItemResult `json:"results"`
		Succeeded int                    `json:"succeeded"`
		Failed    int                    `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &batch); err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 2 || batch.Failed != 1 || batch.Results[2].ErrorCode != "not_found" {
		t.Fatalf("batch archive result = %+v", batch)
	}
}

func TestAssetArchiveSuggestionsAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	store := m.pg.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("archive-suggest-api-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var refID int64
	key := fmt.Sprintf("archive-suggest-api-%d", stamp)
	if err := m.pg.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1, 'intranet', 'host', $2, $2) RETURNING id`, scope.ID, key).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, last_seen)
VALUES ($1,$2,$3,$3,'workgroup', now() - interval '40 days')`, refID, scope.ID, key); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`UPDATE asset_refs SET last_seen = now() - interval '40 days' WHERE id=$1`, refID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/intranet/archive-suggestions?company_id=%d", companyID), nil)
	req.SetPathValue("plane", "intranet")
	rec := httptest.NewRecorder()
	s.assetPlaneArchiveSuggestions(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive suggestions status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out db.AssetArchiveSuggestionList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ThresholdDays != db.AssetFreshnessStaleDays || len(out.Items) != 1 || out.Items[0].RefID != refID {
		t.Fatalf("archive suggestions = %+v", out)
	}
}
