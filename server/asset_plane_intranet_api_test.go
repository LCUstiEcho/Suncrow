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

func TestAssetPlaneDHCPLeaseImportPG(t *testing.T) {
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
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("dhcp-api-%d", stamp), "")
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
VALUES ($1,'intranet','host',$2,'DHCP-API-HOST') RETURNING id`,
		scope.ID, fmt.Sprintf("dhcp-api-host-%d", stamp)).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,'DHCP-API-HOST','workgroup')`, refID, scope.ID, fmt.Sprintf("dhcp-api-host-%d", stamp)); err != nil {
		t.Fatal(err)
	}

	s := &Server{m: &Manager{pg: d, assets: d.Assets()}, jwtKey: []byte("asset-plane-dhcp-api-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	base := fmt.Sprintf("/api/asset-planes/intranet/items/%d/dhcp-leases?company_id=%d", refID, companyID)
	resp := post(base, fmt.Sprintf(`{
		"full": true,
		"started_at": %q,
		"leases": [{
			"lease_id": "api-lease-1",
			"ip_address": "10.30.0.5",
			"mac_address": "aa:bb:cc:dd:ee:05",
			"extra": {"password": "super-secret", "note": "visible-note"}
		}]
	}`, time.Now().UTC().Format(time.RFC3339)))
	if resp.Code != http.StatusOK {
		t.Fatalf("import DHCP leases: %d %s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	if !strings.Contains(body, `"dhcp_lease":1`) || strings.Contains(body, "super-secret") {
		t.Fatalf("DHCP import response=%s", body)
	}

	detail := get(fmt.Sprintf("/api/asset-planes/intranet/items/%d?company_id=%d", refID, companyID))
	if detail.Code != http.StatusOK {
		t.Fatalf("detail after DHCP import: %d %s", detail.Code, detail.Body.String())
	}
	if text := detail.Body.String(); !strings.Contains(text, "10.30.0.5") || strings.Contains(text, "super-secret") {
		t.Fatalf("DHCP address missing or secret leaked: %s", text)
	}

	bad := post(base, `{"leases":[{"ip_address":"not-an-ip"}]}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid DHCP address status=%d body=%s", bad.Code, bad.Body.String())
	}
	wrongPlane := post(fmt.Sprintf("/api/asset-planes/cloud/items/%d/dhcp-leases?company_id=%d", refID, companyID),
		`{"leases":[{"ip_address":"10.30.0.6"}]}`)
	if wrongPlane.Code != http.StatusBadRequest {
		t.Fatalf("DHCP import on cloud plane status=%d body=%s", wrongPlane.Code, wrongPlane.Body.String())
	}
}
