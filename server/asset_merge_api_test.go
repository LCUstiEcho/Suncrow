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

func TestAssetMergeRoutesResolve(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	for _, tc := range []struct {
		method  string
		path    string
		pattern string
	}{
		{http.MethodPost, "/api/asset-planes/intranet/merge-preview", "POST /api/asset-planes/{plane}/merge-preview"},
		{http.MethodPost, "/api/asset-planes/cloud/merge", "POST /api/asset-planes/{plane}/merge"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if _, pattern := mux.Handler(req); pattern != tc.pattern {
			t.Fatalf("%s %s matched %q, want %q", tc.method, tc.path, pattern, tc.pattern)
		}
	}
}

func TestAssetPlaneMergeAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	store := m.pg.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("merge-api-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })
	otherID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("merge-api-other-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(otherID, true) })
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
	src := insertHost(fmt.Sprintf("merge-api-src-%d", stamp))
	tgt := insertHost(fmt.Sprintf("merge-api-tgt-%d", stamp))

	call := func(handler func(http.ResponseWriter, *http.Request), plane, body string, companyID int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/asset-planes/%s/merge?company_id=%d", plane, companyID), strings.NewReader(body))
		req.SetPathValue("plane", plane)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}
	previewBody := fmt.Sprintf(`{"source_ref_id":%d,"target_ref_id":%d}`, src, tgt)
	rec := call(s.previewAssetPlaneMerge, "intranet", previewBody, companyID)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var preview db.AssetMergeReport
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.DryRun || preview.Source.RefID != src || preview.Target.RefID != tgt {
		t.Fatalf("preview body = %s", rec.Body.String())
	}
	// Missing reason -> 400.
	rec = call(s.mergeAssetPlaneRefs, "intranet", previewBody, companyID)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "asset_merge_reason_required") {
		t.Fatalf("missing reason status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Unknown field in body -> 400.
	rec = call(s.mergeAssetPlaneRefs, "intranet", fmt.Sprintf(`{"source_ref_id":%d,"target_ref_id":%d,"reason":"x","bogus":1}`, src, tgt), companyID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d body=%s", rec.Code, rec.Body.String())
	}
	// External plane is not mergeable here.
	rec = call(s.previewAssetPlaneMerge, "external", previewBody, companyID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("external plane status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Cross-scope refs are invisible -> 404.
	rec = call(s.previewAssetPlaneMerge, "intranet", previewBody, otherID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-scope preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Merge with reason succeeds.
	mergeBody := fmt.Sprintf(`{"source_ref_id":%d,"target_ref_id":%d,"reason":"api test merge","field_choices":{}}`, src, tgt)
	rec = call(s.mergeAssetPlaneRefs, "intranet", mergeBody, companyID)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status=%d body=%s", rec.Code, rec.Body.String())
	}
	var report db.AssetMergeReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.DryRun || report.Target.RefID != tgt || report.Source.RefID != src {
		t.Fatalf("merge body = %s", rec.Body.String())
	}
	// Second merge of the same source -> 409.
	rec = call(s.mergeAssetPlaneRefs, "intranet", mergeBody, companyID)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "asset_merge_source_already_merged") {
		t.Fatalf("second merge status=%d body=%s", rec.Code, rec.Body.String())
	}
}
