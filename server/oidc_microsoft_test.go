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
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestMicrosoftOIDCVerifyIDToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "test-key"
	const tenant = "00000000-0000-0000-0000-000000000001"
	const clientID = "00000000-0000-0000-0000-000000000002"
	var issuer string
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
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": kid,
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
			TenantID: tenant, ClientID: clientID, AllowedTenants: map[string]struct{}{tenant: {}}, Issuer: issuer,
		},
		client:                     srv.Client(),
		allowNonMicrosoftEndpoints: true,
		keys:                       map[string]*rsa.PublicKey{},
	}
	now := time.Now()
	sign := func(claims jwt.MapClaims) string {
		t.Helper()
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = kid
		raw, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	validClaims := func() jwt.MapClaims {
		return jwt.MapClaims{
			"iss": issuer, "aud": clientID, "sub": "pairwise", "oid": "object-id",
			"tid": tenant, "nonce": "expected-nonce",
			"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		}
	}

	identity, err := oidc.verifyIDToken(t.Context(), sign(validClaims()), "expected-nonce")
	if err != nil || identity.Subject != "object-id" {
		t.Fatalf("valid token: identity=%+v err=%v", identity, err)
	}
	if _, err := oidc.verifyIDToken(t.Context(), sign(validClaims()), "wrong-nonce"); err == nil {
		t.Fatal("wrong nonce was accepted")
	}
	claims := validClaims()
	claims["tid"] = "00000000-0000-0000-0000-000000000099"
	if _, err := oidc.verifyIDToken(t.Context(), sign(claims), "expected-nonce"); err == nil {
		t.Fatal("wrong tenant was accepted")
	}
	claims = validClaims()
	claims["exp"] = now.Add(-3 * time.Minute).Unix()
	if _, err := oidc.verifyIDToken(t.Context(), sign(claims), "expected-nonce"); err == nil {
		t.Fatal("expired token was accepted")
	}
	if _, err := oidc.verifyIDToken(t.Context(), strings.Repeat("x", 20), "expected-nonce"); err == nil {
		t.Fatal("malformed token was accepted")
	}
}

func TestMicrosoftOIDCRefreshesRotatedSigningKey(t *testing.T) {
	oldKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const oldKid = "old-key"
	const newKid = "new-key"
	const tenant = "00000000-0000-0000-0000-000000000001"
	const clientID = "00000000-0000-0000-0000-000000000002"
	var issuer string
	var servedKey = &newKey.PublicKey
	var servedKid = newKid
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
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": servedKid,
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(servedKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(servedKey.E)).Bytes()),
			}},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	issuer = srv.URL

	oidc := &microsoftOIDC{
		cfg: microsoftOIDCConfig{
			TenantID: tenant, ClientID: clientID, AllowedTenants: map[string]struct{}{tenant: {}}, Issuer: issuer,
		},
		client:                     srv.Client(),
		allowNonMicrosoftEndpoints: true,
		keys:                       map[string]*rsa.PublicKey{oldKid: &oldKey.PublicKey},
		keysExp:                    time.Now().Add(time.Hour),
	}
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": issuer, "aud": clientID, "oid": "object-id",
		"tid": tenant, "nonce": "expected-nonce",
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	})
	token.Header["kid"] = newKid
	raw, err := token.SignedString(newKey)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := oidc.verifyIDToken(t.Context(), raw, "expected-nonce")
	if err != nil || identity.Subject != "object-id" {
		t.Fatalf("rotated key: identity=%+v err=%v", identity, err)
	}
}

func TestMicrosoftOIDCStateRoundTripAndTamper(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	raw, err := s.signOIDCState("state", "nonce", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	claims, ok := s.parseOIDCState(raw)
	if !ok || claims.State != "state" || claims.Nonce != "nonce" || claims.Verifier != "verifier" {
		t.Fatalf("state round trip = %+v, ok=%v", claims, ok)
	}
	parts := strings.Split(raw, ".")
	parts[2] = "A" + parts[2][1:]
	if _, ok := s.parseOIDCState(strings.Join(parts, ".")); ok {
		t.Fatal("tampered state was accepted")
	}
}

func TestSSOExchangeCodeIsOneTime(t *testing.T) {
	s := &Server{ssoCodes: map[string]ssoExchange{}}
	code, err := s.newSSOExchangeCode("token", time.Now().Add(time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := s.takeSSOExchangeCode(code)
	if !ok || first.Token != "token" {
		t.Fatalf("first exchange = %+v, ok=%v", first, ok)
	}
	if second, ok := s.takeSSOExchangeCode(code); ok {
		t.Fatalf("exchange code was reusable: %+v", second)
	}
}

func TestAuthSSOExchangeReturnsMustChangePassword(t *testing.T) {
	s := &Server{ssoCodes: map[string]ssoExchange{}}
	code, err := s.newSSOExchangeCode("token-123", time.Now().Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/exchange", strings.NewReader(`{"code":"`+code+`"}`))
	rec := httptest.NewRecorder()
	s.authSSOExchange(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token              string `json:"token"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Token != "token-123" || !out.MustChangePassword {
		t.Fatalf("exchange response = %+v", out)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestMicrosoftOIDCFromEnv(t *testing.T) {
	const tenant = "00000000-0000-0000-0000-000000000001"
	const client = "00000000-0000-0000-0000-000000000002"
	t.Setenv("SUNCROW_OIDC_MICROSOFT_ENABLED", "true")
	t.Setenv("SUNCROW_OIDC_MICROSOFT_TENANT_ID", tenant)
	t.Setenv("SUNCROW_OIDC_MICROSOFT_CLIENT_ID", client)
	t.Setenv("SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET", "secret")
	t.Setenv("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL", "https://suncrow.example/api/auth/oidc/microsoft/callback")
	t.Setenv("SUNCROW_OIDC_MICROSOFT_ALLOWED_TENANTS", "")
	t.Setenv("SUNCROW_OIDC_MICROSOFT_JIT_ENABLED", "")
	oidc, err := microsoftOIDCFromEnv()
	if err != nil || oidc == nil {
		t.Fatalf("valid config: oidc=%v err=%v", oidc, err)
	}
	if got := oidc.providerID(); got != "microsoft:"+tenant {
		t.Fatalf("providerID=%q", got)
	}
	t.Setenv("SUNCROW_OIDC_MICROSOFT_TENANT_ID", "organizations")
	if _, err := microsoftOIDCFromEnv(); err == nil {
		t.Fatal("multi-tenant sentinel was accepted")
	}
	t.Setenv("SUNCROW_OIDC_MICROSOFT_ENABLED", "false")
	if oidc, err := microsoftOIDCFromEnv(); err != nil || oidc != nil {
		t.Fatalf("disabled config: oidc=%v err=%v", oidc, err)
	}
}
