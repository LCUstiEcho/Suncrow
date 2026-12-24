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

func TestAccessReadableHidesPlaneFromOperatorsWhenDisabled(t *testing.T) {
	s := &Server{}
	cfg := db.AccessPlaneConfig{Enabled: false}
	operator := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/access/sessions", nil),
		&Principal{User: &db.User{ID: 1, Username: "op", Role: "operator"}})
	rec := httptest.NewRecorder()
	if s.accessReadable(rec, operator, cfg) {
		t.Fatal("operator can read a disabled Access Plane")
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("operator status=%d, want 404", rec.Code)
	}

	admin := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/access/sessions", nil),
		&Principal{User: &db.User{ID: 2, Username: "admin", Role: "admin"}})
	rec = httptest.NewRecorder()
	if !s.accessReadable(rec, admin, cfg) {
		t.Fatal("SystemAdmin cannot read history while Access is disabled")
	}
}

func TestAccessPlaneAPIConfigAndSecrets(t *testing.T) {
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })

	rec, _ := h.do(http.MethodPut, "/api/access/settings", h.token, map[string]any{
		"enabled": true, "c2_enabled": true, "task_egress_enabled": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = h.do(http.MethodGet, "/api/access/status", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("status body: %v", err)
	}
	if status["enabled"] != true || status["c2_enabled"] != true || status["task_egress_enabled"] != false {
		t.Fatalf("status flags = %#v", status)
	}
	if _, exists := status["policy_epoch"]; exists {
		t.Fatal("status must not expose the policy epoch")
	}

	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("Access API %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM postex_actions WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM postex_sessions WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM webshell_connections WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM c2_providers WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})
	wsHost := fmt.Sprintf("shell-%d.example.test", suffix)
	var assetID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO assets(type, url, domain, root_domain, port, company_id)
VALUES ('endpoint',$2,$3,'example.test',80,$1)
RETURNING id`, companyID, "http://"+wsHost+"/shell.php", wsHost).Scan(&assetID); err != nil {
		t.Fatal(err)
	}

	const wsPassword = "api-webshell-secret"
	rec, _ = h.do(http.MethodPost, "/api/webshell/connections", h.token, map[string]any{
		"company_id": companyID,
		"asset_id":   assetID,
		"transport":  "direct",
		"name":       "api-ws",
		"url":        "http://" + wsHost + "/shell.php",
		"shell_type": "php",
		"secret":     map[string]any{"password": wsPassword},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create webshell: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), wsPassword) {
		t.Fatal("create webshell response leaked the secret")
	}
	var wsOut struct {
		SecretSet bool `json:"secret_set"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &wsOut)
	if !wsOut.SecretSet {
		t.Fatal("secret_set is false")
	}
	rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/webshell/connections?company=%d", companyID), h.token, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), wsPassword) {
		t.Fatalf("list webshell: %d %s", rec.Code, rec.Body.String())
	}

	const c2Cert = "api-mtls-secret"
	rec, _ = h.do(http.MethodPost, "/api/c2/providers", h.token, map[string]any{
		"name":       "api-sliver",
		"company_id": companyID,
		"endpoint":   "grpc+tls://127.0.0.1:31337",
		"tls_mode":   "verify",
		"credential": map[string]any{"cert": c2Cert, "key": "key", "ca": "ca", "token": "operator-token"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create c2: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), c2Cert) {
		t.Fatal("create c2 response leaked the credential")
	}
	rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/c2/providers?company=%d", companyID), h.token, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), c2Cert) {
		t.Fatalf("list c2: %d %s", rec.Code, rec.Body.String())
	}

	rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/access/overview?company=%d", companyID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAccessSessionAttachDetachRequiresC2(t *testing.T) {
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })
	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: true, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("Access Attach %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	attachHost := fmt.Sprintf("attach-%d.example.test", suffix)
	var assetID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id)
VALUES ('subdomain',$2,'example.test',$1)
RETURNING id`, companyID, attachHost).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	var providerID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO c2_providers(name, company_id, endpoint)
VALUES ('attach-sliver',$1,'grpc+tls://127.0.0.1:31337')
RETURNING id`, companyID).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	var sessionID int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO postex_sessions
    (kind, session_kind, company_id, c2_provider_id, external_id, status,
     target_host, target_host_source)
VALUES ('c2','beacon',$1,$2,'ext-attach','active',$3,'hostname')
RETURNING id`, companyID, providerID, attachHost).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM postex_actions WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM postex_sessions WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM c2_providers WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	rec, _ := h.do(http.MethodPost, fmt.Sprintf("/api/access/sessions/%d/attach", sessionID), h.token, map[string]any{
		"asset_id": assetID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body.String())
	}
	var attached struct {
		AttributionStatus   string `json:"attribution_status"`
		AttributionMethod   string `json:"attribution_method"`
		AttributionRevision int64  `json:"attribution_revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &attached); err != nil {
		t.Fatal(err)
	}
	if attached.AttributionStatus != "confirmed" || attached.AttributionMethod != "identity_match" || attached.AttributionRevision != 1 {
		t.Fatalf("attached = %+v", attached)
	}

	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/access/sessions/%d/detach", sessionID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detach: %d %s", rec.Code, rec.Body.String())
	}
	var detached struct {
		AttributionStatus   string `json:"attribution_status"`
		AssetID             *int64 `json:"asset_id"`
		AttributionRevision int64  `json:"attribution_revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detached); err != nil {
		t.Fatal(err)
	}
	if detached.AttributionStatus != "unattributed" || detached.AssetID != nil || detached.AttributionRevision != 2 {
		t.Fatalf("detached = %+v", detached)
	}
}

func TestAccessP1EndpointsFailClosed(t *testing.T) {
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })
	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	rec, _ := h.do(http.MethodPost, "/api/access/sessions/1/actions", h.token, map[string]any{
		"action": "exec", "task_id": 1, "command": "whoami",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("exec without Idempotency-Key: %d %s", rec.Code, rec.Body.String())
	}

	rec, _ = h.do(http.MethodPost, "/api/access/actions/preview", h.token, map[string]any{
		"session_id": 999999, "action": "exec", "task_id": 1, "command": "whoami",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("preview missing session: %d %s", rec.Code, rec.Body.String())
	}

	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: false, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}
	rec, _ = h.do(http.MethodPost, "/api/webshell/connections/1/probe", h.token, map[string]any{"task_id": 1})
	if rec.Code != http.StatusConflict {
		t.Fatalf("probe while disabled: %d %s", rec.Code, rec.Body.String())
	}
}

func TestC2TestAllowedWhileC2DisabledSyncBlocked(t *testing.T) {
	// The assertion below is for an unconfigured C2 adapter (503). A developer
	// .env may set SUNCROW_C2_ADAPTER_SOCKET; clear it so the test is hermetic.
	t.Setenv("SUNCROW_C2_ADAPTER_SOCKET", "")
	h := newScanAPIHarness(t)
	before, err := h.s.m.pg.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.SetAccessPlaneConfig(before) })
	if err := h.s.m.pg.SetAccessPlaneConfig(db.AccessPlaneConfig{
		Enabled: true, C2Enabled: false, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("C2 Test Gate %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM c2_providers WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = h.s.m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	rec, out := h.do(http.MethodPost, "/api/c2/providers", h.token, map[string]any{
		"name":       "gate-sliver",
		"company_id": companyID,
		"endpoint":   "grpc+tls://127.0.0.1:31337",
		"tls_mode":   "verify",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create c2: %d %s", rec.Code, rec.Body.String())
	}
	providerID := int64(out["id"].(float64))

	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/c2/providers/%d/test", providerID), h.token, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("test while C2 disabled: %d %s", rec.Code, rec.Body.String())
	}
	var testOut map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &testOut); err != nil {
		t.Fatal(err)
	}
	if testOut["code"] != "sliver_adapter_not_configured" {
		t.Fatalf("test code = %#v", testOut["code"])
	}

	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/c2/providers/%d/sync", providerID), h.token, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("sync while C2 disabled: %d %s", rec.Code, rec.Body.String())
	}
}
