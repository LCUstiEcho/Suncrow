package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetPlaneAPIResponseRedactionPG(t *testing.T) {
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
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("plane-redact-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := d.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1,'intranet','host',$2,'SECRET-REDACTION-HOST') RETURNING id`,
		scope.ID, fmt.Sprintf("plane-redact-host-%d", stamp)).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state, extra)
VALUES ($1,$2,$3,'SECRET-REDACTION-HOST','workgroup',$4::jsonb)`,
		refID, scope.ID, fmt.Sprintf("plane-redact-host-%d", stamp), `{
			"password":"plain-password-123",
			"safe":"visible-value",
			"nested":{"client_secret":"secret-value-456"},
			"note":"Authorization: Bearer tok-value-789"
		}`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id, method, confidence, evidence)
VALUES ($1,$2,'internal_scan',$3,'port-scan',0.9,$4::jsonb)`,
		scope.ID, refID, fmt.Sprintf("plane-redact-obs-%d", stamp), `{"token":"observation-secret-321"}`); err != nil {
		t.Fatal(err)
	}

	mgr := &Manager{pg: d, assets: d.Assets()}
	s := &Server{m: mgr, jwtKey: []byte("asset-plane-redaction-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	paths := []string{
		fmt.Sprintf("/api/asset-planes/intranet/items?company_id=%d", companyID),
		fmt.Sprintf("/api/asset-planes/intranet/items/%d?company_id=%d", refID, companyID),
	}
	for _, path := range paths {
		rec := get(path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, secret := range []string{
			"plain-password-123",
			"secret-value-456",
			"tok-value-789",
			"observation-secret-321",
		} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s leaked %q: %s", path, secret, body)
			}
		}
		if strings.Contains(body, `"evidence"`) {
			t.Fatalf("%s included evidence: %s", path, body)
		}
		if !strings.Contains(body, "visible-value") {
			t.Fatalf("%s lost safe field: %s", path, body)
		}
	}
}
