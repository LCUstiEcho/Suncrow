package server

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func decodeSSOStatus(t *testing.T, rec *httptest.ResponseRecorder) microsoftSSOStatusResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out microsoftSSOStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAdminMicrosoftSSOStatusUnconfigured(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.adminMicrosoftSSOStatus(rec, httptest.NewRequest(http.MethodGet, "/api/admin/sso/microsoft/status", nil))
	out := decodeSSOStatus(t, rec)
	if out.Configured {
		t.Fatalf("unconfigured server reported configured: %+v", out)
	}
	if !strings.Contains(out.Error, "not configured") {
		t.Fatalf("error = %q", out.Error)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}

	broken := &Server{microsoftOIDCErr: "SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET is required"}
	rec = httptest.NewRecorder()
	broken.adminMicrosoftSSOStatus(rec, httptest.NewRequest(http.MethodGet, "/api/admin/sso/microsoft/status", nil))
	out = decodeSSOStatus(t, rec)
	if out.Configured || out.Error != "SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET is required" {
		t.Fatalf("startup error not reported: %+v", out)
	}
}

func TestAdminMicrosoftSSOStatusProbesDiscoveryAndKeys(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "00000000-0000-0000-0000-000000000001"
	const otherTenant = "00000000-0000-0000-0000-000000000099"
	const clientID = "00000000-0000-0000-0000-000000000002"
	const secret = "super-secret-value"
	var issuer string
	var keysStatus atomic.Int32 // 0 = healthy, 1 = keys endpoint 500
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/keys",
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		if keysStatus.Load() != 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": "kid-1",
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	issuer = srv.URL
	oidc := &microsoftOIDC{
		cfg: microsoftOIDCConfig{
			TenantID: tenant, ClientID: clientID, ClientSecret: secret,
			RedirectURL:    "https://suncrow.example/api/auth/oidc/microsoft/callback",
			AllowedTenants: map[string]struct{}{tenant: {}, otherTenant: {}},
			Issuer:         issuer,
		},
		client:                     srv.Client(),
		allowNonMicrosoftEndpoints: true,
		keys:                       map[string]*rsa.PublicKey{},
	}
	s := &Server{microsoftOIDC: oidc}
	rec := httptest.NewRecorder()
	s.adminMicrosoftSSOStatus(rec, httptest.NewRequest(http.MethodGet, "/api/admin/sso/microsoft/status", nil))
	out := decodeSSOStatus(t, rec)
	if !out.Configured || !out.DiscoveryOK || !out.SigningKeysOK || out.Error != "" {
		t.Fatalf("healthy probe = %+v", out)
	}
	if out.ProviderID != "microsoft:"+tenant || out.TenantID != tenant || out.ClientID != clientID || out.RedirectURL == "" {
		t.Fatalf("config fields = %+v", out)
	}
	if len(out.AllowedTenants) != 2 || out.AllowedTenants[0] != tenant || out.AllowedTenants[1] != otherTenant {
		t.Fatalf("allowed_tenants = %v", out.AllowedTenants)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("response leaked the client secret: %s", rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}

	keysStatus.Store(1)
	rec = httptest.NewRecorder()
	s.adminMicrosoftSSOStatus(rec, httptest.NewRequest(http.MethodGet, "/api/admin/sso/microsoft/status", nil))
	out = decodeSSOStatus(t, rec)
	if !out.Configured || !out.DiscoveryOK || out.SigningKeysOK || !strings.Contains(out.Error, "500") {
		t.Fatalf("key failure probe = %+v", out)
	}
}
