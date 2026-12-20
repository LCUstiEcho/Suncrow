package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	microsoftOIDCStateCookie = "suncrow_oidc_state"
	microsoftOIDCStateTTL    = 10 * time.Minute
	microsoftOIDCSessionTTL  = 24 * time.Hour
	microsoftOIDCTimeout     = 15 * time.Second
	ssoExchangeTTL           = time.Minute
	ssoExchangeMaxEntries    = 2048
)

type microsoftOIDCConfig struct {
	TenantID       string
	ClientID       string
	ClientSecret   string
	RedirectURL    string
	AllowedTenants map[string]struct{}
	Issuer         string
}

type microsoftOIDC struct {
	cfg    microsoftOIDCConfig
	client *http.Client

	// allowNonMicrosoftEndpoints is set only in tests that point discovery at a
	// local TLS server. Production discovery is pinned to Microsoft's login host.
	allowNonMicrosoftEndpoints bool

	mu           sync.Mutex
	discovery    *microsoftOIDCDiscovery
	discoveryExp time.Time
	keys         map[string]*rsa.PublicKey
	keysExp      time.Time
}

type microsoftOIDCDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type microsoftIdentity struct {
	Subject string
}

type oidcStateClaims struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	jwt.RegisteredClaims
}

type ssoExchange struct {
	Token              string
	ExpiresAt          time.Time
	MustChangePassword bool
}

func microsoftOIDCFromEnv() (*microsoftOIDC, error) {
	if !envBoolean("SUNCROW_OIDC_MICROSOFT_ENABLED") {
		return nil, nil
	}
	if envBoolean("SUNCROW_OIDC_MICROSOFT_JIT_ENABLED") {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_JIT_ENABLED is not supported; bind identities from user management")
	}
	tenantRaw := strings.TrimSpace(os.Getenv("SUNCROW_OIDC_MICROSOFT_TENANT_ID"))
	tenantUUID, err := uuid.Parse(tenantRaw)
	if err != nil {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_TENANT_ID must be the Entra tenant GUID")
	}
	tenantID := tenantUUID.String()
	clientRaw := strings.TrimSpace(os.Getenv("SUNCROW_OIDC_MICROSOFT_CLIENT_ID"))
	clientUUID, err := uuid.Parse(clientRaw)
	if err != nil {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_CLIENT_ID must be the Entra application (client) GUID")
	}
	clientID := clientUUID.String()
	clientSecret := strings.TrimSpace(os.Getenv("SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET"))
	if clientSecret == "" {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_CLIENT_SECRET is required")
	}
	redirectURL := strings.TrimSpace(os.Getenv("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL"))
	redirect, err := url.Parse(redirectURL)
	if err != nil || !redirect.IsAbs() || redirect.Host == "" {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL must be an absolute URL")
	}
	if redirect.User != nil || redirect.Fragment != "" || redirect.RawQuery != "" {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL must not contain credentials, a query or a fragment")
	}
	if redirect.Path != "/api/auth/oidc/microsoft/callback" {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL path must be /api/auth/oidc/microsoft/callback")
	}
	if redirect.Scheme != "https" && !(redirect.Scheme == "http" && isLoopbackHost(redirect.Hostname())) {
		return nil, errors.New("SUNCROW_OIDC_MICROSOFT_REDIRECT_URL must use HTTPS")
	}

	allowed := map[string]struct{}{strings.ToLower(tenantID): {}}
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_OIDC_MICROSOFT_ALLOWED_TENANTS")); raw != "" {
		allowed = map[string]struct{}{}
		for _, item := range strings.Split(raw, ",") {
			id := strings.TrimSpace(item)
			if _, err := uuid.Parse(id); err != nil {
				return nil, fmt.Errorf("SUNCROW_OIDC_MICROSOFT_ALLOWED_TENANTS contains an invalid tenant GUID %q", id)
			}
			allowed[strings.ToLower(id)] = struct{}{}
		}
		if _, ok := allowed[strings.ToLower(tenantID)]; !ok {
			return nil, errors.New("SUNCROW_OIDC_MICROSOFT_ALLOWED_TENANTS must include the configured tenant")
		}
	}

	cfg := microsoftOIDCConfig{
		TenantID:       tenantID,
		ClientID:       clientID,
		ClientSecret:   clientSecret,
		RedirectURL:    redirectURL,
		AllowedTenants: allowed,
		Issuer:         "https://login.microsoftonline.com/" + tenantID + "/v2.0",
	}
	client := &http.Client{
		Timeout: microsoftOIDCTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Hostname(), "login.microsoftonline.com") {
				return errors.New("OIDC endpoint redirect left Microsoft login")
			}
			return nil
		},
	}
	return &microsoftOIDC{cfg: cfg, client: client, keys: map[string]*rsa.PublicKey{}}, nil
}

func envBoolean(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (o *microsoftOIDC) providerID() string {
	return "microsoft:" + strings.ToLower(o.cfg.TenantID)
}

func (o *microsoftOIDC) endpointAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return false
	}
	if o.allowNonMicrosoftEndpoints {
		return u.Scheme == "https" || u.Scheme == "http"
	}
	return u.Scheme == "https" && strings.EqualFold(u.Hostname(), "login.microsoftonline.com")
}

func (o *microsoftOIDC) discoveryDocument(ctx context.Context) (*microsoftOIDCDiscovery, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.discovery != nil && time.Now().Before(o.discoveryExp) {
		copy := *o.discovery
		return &copy, nil
	}
	discovery, err := o.fetchDiscovery(ctx)
	if err != nil {
		return nil, err
	}
	o.discovery = discovery
	o.discoveryExp = time.Now().Add(time.Hour)
	copy := *discovery
	return &copy, nil
}

// fetchDiscovery performs the network call and validation without reading or
// writing the cache, so the admin diagnostics probe hits Microsoft for real.
func (o *microsoftOIDC) fetchDiscovery(ctx context.Context) (*microsoftOIDCDiscovery, error) {
	discoveryURL := strings.TrimRight(o.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	if !o.endpointAllowed(discoveryURL) {
		return nil, errors.New("invalid Microsoft OIDC discovery URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch Microsoft OIDC discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Microsoft OIDC discovery returned %d", resp.StatusCode)
	}
	var discovery microsoftOIDCDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&discovery); err != nil {
		return nil, fmt.Errorf("decode Microsoft OIDC discovery: %w", err)
	}
	if discovery.Issuer != o.cfg.Issuer ||
		!o.endpointAllowed(discovery.AuthorizationEndpoint) ||
		!o.endpointAllowed(discovery.TokenEndpoint) ||
		!o.endpointAllowed(discovery.JWKSURI) {
		return nil, errors.New("Microsoft OIDC discovery returned an unexpected issuer or endpoint")
	}
	return &discovery, nil
}

func (o *microsoftOIDC) publicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	key, found := o.cachedKey(kid)
	if found {
		return key, nil
	}
	if err := o.refreshKeys(ctx, true); err != nil {
		return nil, err
	}
	key, found = o.cachedKey(kid)
	if !found {
		return nil, errors.New("Microsoft ID token signing key was not found")
	}
	return key, nil
}

func (o *microsoftOIDC) cachedKey(kid string) (*rsa.PublicKey, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Now().After(o.keysExp) {
		return nil, false
	}
	key, ok := o.keys[kid]
	return key, ok
}

func (o *microsoftOIDC) refreshKeys(ctx context.Context, force bool) error {
	o.mu.Lock()
	if !force && time.Now().Before(o.keysExp) && len(o.keys) > 0 {
		o.mu.Unlock()
		return nil
	}
	o.mu.Unlock()

	discovery, err := o.discoveryDocument(ctx)
	if err != nil {
		return err
	}
	keys, err := o.fetchSigningKeys(ctx, discovery.JWKSURI)
	if err != nil {
		return err
	}
	o.mu.Lock()
	o.keys = keys
	o.keysExp = time.Now().Add(time.Hour)
	o.mu.Unlock()
	return nil
}

func (o *microsoftOIDC) fetchSigningKeys(ctx context.Context, jwksURI string) (map[string]*rsa.PublicKey, error) {
	if !o.endpointAllowed(jwksURI) {
		return nil, errors.New("invalid Microsoft OIDC signing key URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch Microsoft OIDC signing keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Microsoft OIDC signing keys returned %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("decode Microsoft OIDC signing keys: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, item := range set.Keys {
		if item.Kty != "RSA" || item.Kid == "" || (item.Use != "" && item.Use != "sig") ||
			(item.Alg != "" && item.Alg != "RS256") {
			continue
		}
		nBytes, errN := base64.RawURLEncoding.DecodeString(item.N)
		eBytes, errE := base64.RawURLEncoding.DecodeString(item.E)
		if errN != nil || errE != nil || len(nBytes) < 256 || len(eBytes) == 0 || len(eBytes) > 4 {
			continue
		}
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: int(new(big.Int).SetBytes(eBytes).Int64())}
		if key.E < 3 || key.E%2 == 0 {
			continue
		}
		keys[item.Kid] = key
	}
	if len(keys) == 0 {
		return nil, errors.New("Microsoft OIDC signing key set was empty")
	}
	return keys, nil
}

// probe performs a live discovery and signing-key fetch for the admin SSO
// diagnostics endpoint. It deliberately bypasses the caches.
func (o *microsoftOIDC) probe(ctx context.Context) (discoveryOK, keysOK bool, err error) {
	discovery, err := o.fetchDiscovery(ctx)
	if err != nil {
		return false, false, err
	}
	if _, err := o.fetchSigningKeys(ctx, discovery.JWKSURI); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func (o *microsoftOIDC) exchangeIdentity(ctx context.Context, code, verifier, nonce string) (*microsoftIdentity, error) {
	discovery, err := o.discoveryDocument(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"client_id":     {o.cfg.ClientID},
		"client_secret": {o.cfg.ClientSecret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {o.cfg.RedirectURL},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, discovery.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("exchange Microsoft authorization code: %w", err)
	}
	defer resp.Body.Close()
	var tokenResponse struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokenResponse); err != nil {
		return nil, fmt.Errorf("decode Microsoft token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK || tokenResponse.Error != "" || tokenResponse.IDToken == "" {
		return nil, errors.New("Microsoft token exchange was rejected")
	}
	return o.verifyIDToken(ctx, tokenResponse.IDToken, nonce)
}

func (o *microsoftOIDC) verifyIDToken(ctx context.Context, raw, nonce string) (*microsoftIdentity, error) {
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodRS256 {
			return nil, errors.New("unexpected Microsoft ID token algorithm")
		}
		kid, _ := token.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("Microsoft ID token has no key id")
		}
		return o.publicKey(ctx, kid)
	}, jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithIssuer(o.cfg.Issuer),
		jwt.WithAudience(o.cfg.ClientID),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(2*time.Minute))
	if err != nil || !token.Valid {
		return nil, errors.New("Microsoft ID token verification failed")
	}
	tid, _ := claims["tid"].(string)
	if _, ok := o.cfg.AllowedTenants[strings.ToLower(tid)]; !ok {
		return nil, errors.New("Microsoft ID token tenant is not allowed")
	}
	tokenNonce, _ := claims["nonce"].(string)
	if nonce == "" || subtle.ConstantTimeCompare([]byte(tokenNonce), []byte(nonce)) != 1 {
		return nil, errors.New("Microsoft ID token nonce does not match")
	}
	oid, _ := claims["oid"].(string)
	if strings.TrimSpace(oid) == "" || len(oid) > 256 {
		return nil, errors.New("Microsoft ID token has no stable object id")
	}
	return &microsoftIdentity{Subject: oid}, nil
}

func (o *microsoftOIDC) authorizationURL(state, nonce, verifier string, discovery *microsoftOIDCDiscovery) string {
	challengeBytes := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {o.cfg.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {o.cfg.RedirectURL},
		"response_mode":         {"query"},
		"scope":                 {"openid profile email"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challengeBytes[:])},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	return discovery.AuthorizationEndpoint + "?" + q.Encode()
}

func randomURLSafe(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (s *Server) signOIDCState(state, nonce, verifier string) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, oidcStateClaims{
		State:    state,
		Nonce:    nonce,
		Verifier: verifier,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "suncrow-oidc-state",
			Audience:  jwt.ClaimStrings{"suncrow-oidc"},
			Subject:   "microsoft",
			ExpiresAt: jwt.NewNumericDate(now.Add(microsoftOIDCStateTTL)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}).SignedString(s.jwtKey)
}

func (s *Server) parseOIDCState(raw string) (*oidcStateClaims, bool) {
	claims := &oidcStateClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected state signing method")
		}
		return s.jwtKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer("suncrow-oidc-state"),
		jwt.WithAudience("suncrow-oidc"),
		jwt.WithExpirationRequired())
	if err != nil || !token.Valid || claims.State == "" || claims.Nonce == "" || claims.Verifier == "" {
		return nil, false
	}
	return claims, true
}

func (s *Server) setOIDCStateCookie(w http.ResponseWriter, r *http.Request, raw string) {
	http.SetCookie(w, &http.Cookie{
		Name:     microsoftOIDCStateCookie,
		Value:    raw,
		Path:     "/api/auth/oidc/microsoft",
		MaxAge:   int(microsoftOIDCStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearOIDCStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     microsoftOIDCStateCookie,
		Value:    "",
		Path:     "/api/auth/oidc/microsoft",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// GET /api/auth/oidc/microsoft/start
func (s *Server) microsoftSSOStart(w http.ResponseWriter, r *http.Request) {
	redirectFailure := func(reason string) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/login?sso_error="+url.QueryEscape(reason), http.StatusFound)
	}
	if s.microsoftOIDC == nil {
		redirectFailure("not_configured")
		return
	}
	discovery, err := s.microsoftOIDC.discoveryDocument(r.Context())
	if err != nil {
		redirectFailure("unavailable")
		return
	}
	state, err := randomURLSafe(32)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "SSO state generation failed")
		return
	}
	nonce, err := randomURLSafe(32)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "SSO nonce generation failed")
		return
	}
	verifier, err := randomURLSafe(32)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "SSO verifier generation failed")
		return
	}
	signed, err := s.signOIDCState(state, nonce, verifier)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "SSO state signing failed")
		return
	}
	s.setOIDCStateCookie(w, r, signed)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, s.microsoftOIDC.authorizationURL(state, nonce, verifier, discovery), http.StatusFound)
}

// GET /api/auth/oidc/microsoft/callback
func (s *Server) microsoftSSOCallback(w http.ResponseWriter, r *http.Request) {
	o := s.microsoftOIDC
	if o == nil {
		http.Redirect(w, r, "/login?sso_error=not_configured", http.StatusFound)
		return
	}
	s.clearOIDCStateCookie(w, r)
	fail := func(reason string, user *db.User) {
		actorID := (*int64)(nil)
		actor := "anonymous"
		if user != nil {
			actorID = &user.ID
			actor = user.Username
		}
		s.recordAuthAudit(r, actorID, actor, authActionLoginFailed, "microsoft", map[string]any{
			"result":     "failure",
			"reason":     reason,
			"method":     "oidc",
			"provider":   "microsoft",
			"user_agent": r.UserAgent(),
		})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/login?sso_error="+url.QueryEscape(reason), http.StatusFound)
	}
	if qerr := strings.TrimSpace(r.URL.Query().Get("error")); qerr != "" {
		fail("provider_error", nil)
		return
	}
	cookie, err := r.Cookie(microsoftOIDCStateCookie)
	if err != nil || cookie.Value == "" {
		fail("state_missing", nil)
		return
	}
	stateClaims, ok := s.parseOIDCState(cookie.Value)
	if !ok || subtle.ConstantTimeCompare([]byte(stateClaims.State), []byte(r.URL.Query().Get("state"))) != 1 {
		fail("state_invalid", nil)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		fail("code_missing", nil)
		return
	}
	identity, err := o.exchangeIdentity(r.Context(), code, stateClaims.Verifier, stateClaims.Nonce)
	if err != nil {
		fail("token_invalid", nil)
		return
	}
	if s.m == nil || s.m.pg == nil {
		fail("service_unavailable", nil)
		return
	}
	pg := s.m.pg
	if pg == nil {
		fail("service_unavailable", nil)
		return
	}
	user, err := pg.GetUserByIdentity(o.providerID(), identity.Subject)
	if err != nil {
		fail("service_unavailable", nil)
		return
	}
	if user == nil {
		fail("identity_not_linked", nil)
		return
	}
	if user.DisabledAt != nil {
		fail("account_disabled", user)
		return
	}
	token, session, err := s.newUserSession(r, user, microsoftOIDCSessionTTL, "")
	if err != nil {
		if errors.Is(err, db.ErrUserDisabled) {
			fail("account_disabled", user)
			return
		}
		fail("session_failed", user)
		return
	}
	exchangeCode, err := s.newSSOExchangeCode(token, session.ExpiresAt, user.MustChangePassword)
	if err != nil {
		_, _ = pg.RevokeSession(session.ID)
		fail("exchange_failed", user)
		return
	}
	_ = pg.MarkUserLogin(user.ID)
	s.recordAuthAudit(r, &user.ID, user.Username, authActionLogin, user.Username, map[string]any{
		"result":     "success",
		"method":     "oidc",
		"provider":   "microsoft",
		"user_agent": r.UserAgent(),
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/login/sso?code="+url.QueryEscape(exchangeCode), http.StatusFound)
}

func (s *Server) newSSOExchangeCode(token string, expiresAt time.Time, mustChangePassword bool) (string, error) {
	code, err := randomURLSafe(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	s.ssoCodesMu.Lock()
	if s.ssoCodes == nil {
		s.ssoCodes = map[string]ssoExchange{}
	}
	for key, item := range s.ssoCodes {
		if now.After(item.ExpiresAt) {
			delete(s.ssoCodes, key)
		}
	}
	if len(s.ssoCodes) >= ssoExchangeMaxEntries {
		s.ssoCodesMu.Unlock()
		return "", errors.New("too many pending SSO exchanges")
	}
	s.ssoCodes[code] = ssoExchange{
		Token:              token,
		ExpiresAt:          now.Add(ssoExchangeTTL),
		MustChangePassword: mustChangePassword,
	}
	s.ssoCodesMu.Unlock()
	return code, nil
}

func (s *Server) takeSSOExchangeCode(code string) (ssoExchange, bool) {
	s.ssoCodesMu.Lock()
	defer s.ssoCodesMu.Unlock()
	item, ok := s.ssoCodes[code]
	if !ok {
		return ssoExchange{}, false
	}
	delete(s.ssoCodes, code)
	if time.Now().After(item.ExpiresAt) {
		return ssoExchange{}, false
	}
	return item, true
}

// POST /api/auth/sso/exchange
func (s *Server) authSSOExchange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid request format")
		return
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		writeErr(w, http.StatusBadRequest, "SSO code is required")
		return
	}
	item, ok := s.takeSSOExchangeCode(code)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "SSO code is invalid or expired")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"token":                item.Token,
		"expires_at":           item.ExpiresAt,
		"must_change_password": item.MustChangePassword,
	})
}
