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

func TestAssetPlaneFieldProvenanceRouteResolves(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	req := httptest.NewRequest(http.MethodGet, "/api/asset-planes/intranet/items/42/field-provenance", nil)
	if _, pattern := mux.Handler(req); pattern != "GET /api/asset-planes/{plane}/items/{refId}/field-provenance" {
		t.Fatalf("field provenance route matched %q", pattern)
	}
}

func TestAssetPlaneFieldProvenanceAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	store := m.pg.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("provenance-api-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(companyID, true) })
	otherID, _, err := m.pg.Companies().UpsertCompany(fmt.Sprintf("provenance-api-other-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Companies().DeleteCompanyWithAssets(otherID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := m.pg.QueryRow(`
		INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
		VALUES ($1, 'intranet', 'host', $2, 'PROV-API-HOST')
		RETURNING id`, scope.ID, fmt.Sprintf("prov-api-host-%d", stamp)).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`
		INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, operating_system, join_state, missing_fields)
		VALUES ($1, $2, $3, 'PROV-API-HOST', 'Windows Server 2022', 'workgroup', $4::text[])`,
		refID, scope.ID, fmt.Sprintf("prov-api-host-%d", stamp), "{owner}"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := m.pg.Exec(`
		INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id,
			method, priority, field_policy, confidence, value, observed_at)
		VALUES
			($1,$2,'operating_system','smb','smb-1','observed',70,'scalar',0.9,$3::jsonb,$4),
			($1,$2,'operating_system','nmap','nmap-1','observed',40,'scalar',0.6,$5::jsonb,$6)`,
		scope.ID, refID, `"Windows Server 2022"`, now, `"authorization: Bearer tok-provenance-secret"`, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	call := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.SetPathValue("plane", "intranet")
		req.SetPathValue("refId", fmt.Sprint(refID))
		rec := httptest.NewRecorder()
		s.assetPlaneItemFieldProvenance(rec, req)
		return rec
	}
	rec := call(fmt.Sprintf("/api/asset-planes/intranet/items/%d/field-provenance?company_id=%d", refID, companyID))
	if rec.Code != http.StatusOK {
		t.Fatalf("field provenance status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "tok-provenance-secret") {
		t.Fatalf("field provenance leaked secret value: %s", rec.Body.String())
	}
	var body db.AssetFieldProvenance
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Fields) != 1 || body.Fields[0].Field != "operating_system" ||
		body.Fields[0].Current.SourceKind != "smb" || len(body.Fields[0].Rejected) != 1 ||
		body.Fields[0].Rejected[0].Reason != "lower_priority" {
		t.Fatalf("field provenance body = %s", rec.Body.String())
	}
	if len(body.Missing) != 1 || body.Missing[0].Field != "owner" || body.Missing[0].Reason != "" {
		t.Fatalf("field provenance missing = %+v", body.Missing)
	}

	if rec := call(fmt.Sprintf("/api/asset-planes/intranet/items/%d/field-provenance?company_id=%d", refID, otherID)); rec.Code != http.StatusNotFound {
		t.Fatalf("out-of-scope status=%d body=%s, want 404", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/asset-planes/external/items/%d/field-provenance?company_id=%d", refID, companyID), nil)
	req.SetPathValue("plane", "external")
	req.SetPathValue("refId", fmt.Sprint(refID))
	rec = httptest.NewRecorder()
	s.assetPlaneItemFieldProvenance(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("external plane status=%d body=%s, want 400", rec.Code, rec.Body.String())
	}
}
