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

func TestAssetViewRoutesResolve(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	for _, tc := range []struct {
		method  string
		path    string
		pattern string
	}{
		{http.MethodGet, "/api/asset-views?plane=external", "GET /api/asset-views"},
		{http.MethodPost, "/api/asset-views", "POST /api/asset-views"},
		{http.MethodPatch, "/api/asset-views/42", "PATCH /api/asset-views/{id}"},
		{http.MethodDelete, "/api/asset-views/42", "DELETE /api/asset-views/{id}"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if _, pattern := mux.Handler(req); pattern != tc.pattern {
			t.Errorf("%s %s matched %q, want %q", tc.method, tc.path, pattern, tc.pattern)
		}
	}
}

func assetViewTestHTTPUser(t *testing.T, d *db.DB, prefix string) *db.User {
	t.Helper()
	user, err := d.CreateUser(db.NewUser{
		Username: fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()),
		Role:     db.UserRoleOperator,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM users WHERE id=$1`, user.ID) })
	return user
}

func callAssetViewHandler(
	t *testing.T,
	handler http.HandlerFunc,
	user *db.User,
	method, target, body string,
	path map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for key, value := range path {
		req.SetPathValue(key, value)
	}
	req = withPrincipal(req, &Principal{User: user})
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestAssetViewsHTTPOwnershipAndValidation(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	alice := assetViewTestHTTPUser(t, m.pg, "view-http-alice")
	bob := assetViewTestHTTPUser(t, m.pg, "view-http-bob")

	createBody := `{"plane":"external","name":"Priority","query_json":{"priority_band":"high","visible_columns":["domain","priority"]},"is_default":true}`
	rec := callAssetViewHandler(t, s.createAssetView, alice, http.MethodPost, "/api/asset-views", createBody, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		View db.AssetSavedView `json:"view"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.View.ID <= 0 || created.View.Plane != "external" || !created.View.IsDefault {
		t.Fatalf("created view = %+v", created.View)
	}

	forged := fmt.Sprintf(`{"plane":"external","name":"Forged","user_id":%d,"query_json":{}}`, bob.ID)
	if rec := callAssetViewHandler(t, s.createAssetView, alice, http.MethodPost, "/api/asset-views", forged, nil); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "user_id_not_allowed") {
		t.Fatalf("forged create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.createAssetView, alice, http.MethodPost, "/api/asset-views",
		`{"plane":"external","name":"Bad","query_json":{"unknown":true}}`, nil); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_query_json") {
		t.Fatalf("invalid query create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.listAssetViews, alice, http.MethodGet, "/api/asset-views", "", nil); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_plane") {
		t.Fatalf("missing plane status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = callAssetViewHandler(t, s.listAssetViews, alice, http.MethodGet, "/api/asset-views?plane=external", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Priority"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	otherList := callAssetViewHandler(t, s.listAssetViews, bob, http.MethodGet, "/api/asset-views?plane=external", "", nil)
	if otherList.Code != http.StatusOK || strings.Contains(otherList.Body.String(), `"Priority"`) {
		t.Fatalf("other list status=%d body=%s", otherList.Code, otherList.Body.String())
	}

	id := fmt.Sprintf("%d", created.View.ID)
	if rec := callAssetViewHandler(t, s.updateAssetView, bob, http.MethodPatch, "/api/asset-views/"+id,
		`{"name":"Stolen"}`, map[string]string{"id": id}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.updateAssetView, alice, http.MethodPatch, "/api/asset-views/"+id,
		`{"plane":"cloud"}`, map[string]string{"id": id}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "immutable_field") {
		t.Fatalf("immutable patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.updateAssetView, alice, http.MethodPatch, "/api/asset-views/"+id,
		`{"name":"Watched","query_json":{"type":"subdomain","visible_columns":["domain","company"]},"is_default":false}`,
		map[string]string{"id": id}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Watched"`) {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.deleteAssetView, bob, http.MethodDelete, "/api/asset-views/"+id, "", map[string]string{"id": id}); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callAssetViewHandler(t, s.deleteAssetView, alice, http.MethodDelete, "/api/asset-views/"+id, "", map[string]string{"id": id}); rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAssetListOffsetLimitsAndExports(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("Offset Limit %d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })

	externalReq := httptest.NewRequest(http.MethodGet, "/api/assets?company_id="+fmt.Sprint(companyID)+"&type=root_domain&offset=10001", nil)
	rec := httptest.NewRecorder()
	s.listAssets(rec, externalReq)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "offset_limit_exceeded") {
		t.Fatalf("external offset status=%d body=%s", rec.Code, rec.Body.String())
	}
	planeReq := httptest.NewRequest(http.MethodGet, "/api/asset-planes/intranet/items?company_id="+fmt.Sprint(companyID)+"&type=host&offset=10001", nil)
	planeReq.SetPathValue("plane", "intranet")
	rec = httptest.NewRecorder()
	s.listAssetPlaneItems(rec, planeReq)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "offset_limit_exceeded") {
		t.Fatalf("plane offset status=%d body=%s", rec.Code, rec.Body.String())
	}

	exportReq := httptest.NewRequest(http.MethodGet, "/api/asset-planes/intranet/items/export?format=csv&company_id="+fmt.Sprint(companyID)+"&offset=10001", nil)
	exportReq.SetPathValue("plane", "intranet")
	rec = httptest.NewRecorder()
	s.exportAssetPlaneItems(rec, exportReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("plane export offset status=%d body=%s", rec.Code, rec.Body.String())
	}
	externalExportReq := httptest.NewRequest(http.MethodGet, "/api/assets/export?format=csv&company_id="+fmt.Sprint(companyID)+"&type=root_domain&offset=10001", nil)
	rec = httptest.NewRecorder()
	s.exportAssets(rec, externalExportReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("external export offset status=%d body=%s", rec.Code, rec.Body.String())
	}
}
