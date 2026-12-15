package assetplane

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type EntraOptions struct {
	TenantID               string
	ClientID               string
	ClientSecret           string
	ClientCertPEM          string
	ClientKeyPEM           string
	CloudEnv               string
	TokenURL               string
	GraphBaseURL           string
	GraphResource          string
	ARMTokenURL            string
	ARMBaseURL             string
	ARMResource            string
	Timeout                time.Duration
	CollectPIM             bool
	CollectCA              bool
	CollectRBAC            bool
	CollectIntune          bool
	CollectAppGrants       bool
	CollectFederation      bool
	CollectExternalTenants bool
}

func ParseEntraOptions(src SourceRuntime) (EntraOptions, error) {
	tenantID := strings.TrimSpace(stringValue(src.Config["tenant_id"]))
	clientID := strings.TrimSpace(stringValue(src.Config["client_id"]))
	if tenantID == "" || clientID == "" {
		return EntraOptions{}, errors.New("entra_directory config.tenant_id and config.client_id are required")
	}
	env := strings.ToLower(strings.TrimSpace(stringValue(src.Config["cloud_environment"])))
	if env == "" {
		env = "global"
	}
	loginBase := "https://login.microsoftonline.com"
	graphBase := "https://graph.microsoft.com"
	armBase := "https://management.azure.com"
	switch env {
	case "global":
	case "usgov", "usgovernment":
		env = "usgovernment"
		loginBase = "https://login.microsoftonline.us"
		graphBase = "https://graph.microsoft.us"
		armBase = "https://management.usgovcloudapi.net"
	case "china", "mooncake":
		env = "china"
		loginBase = "https://login.partner.microsoftonline.cn"
		graphBase = "https://microsoftgraph.chinacloudapi.cn"
		armBase = "https://management.chinacloudapi.cn"
	default:
		return EntraOptions{}, fmt.Errorf("unsupported cloud_environment %q", env)
	}
	tokenURL := strings.TrimSpace(stringValue(src.Config["token_url"]))
	if tokenURL == "" {
		tokenURL = strings.TrimSuffix(loginBase, "/") + "/" + url.PathEscape(tenantID) + "/oauth2/v2.0/token"
	}
	armTokenURL := strings.TrimSpace(stringValue(src.Config["arm_token_url"]))
	if armTokenURL == "" {
		armTokenURL = tokenURL
	}
	graphBaseURL := strings.TrimRight(strings.TrimSpace(stringValue(src.Config["graph_base_url"])), "/")
	if graphBaseURL == "" {
		graphBaseURL = strings.TrimRight(graphBase, "/") + "/v1.0"
	}
	armBaseURL := strings.TrimRight(strings.TrimSpace(stringValue(src.Config["arm_base_url"])), "/")
	if armBaseURL == "" {
		armBaseURL = strings.TrimRight(armBase, "/")
	}
	graphResource := strings.TrimRight(strings.TrimSpace(stringValue(src.Config["graph_resource"])), "/")
	if graphResource == "" {
		graphResource = strings.TrimRight(graphBase, "/")
	}
	armResource := strings.TrimRight(strings.TrimSpace(stringValue(src.Config["arm_resource"])), "/")
	if armResource == "" {
		armResource = strings.TrimRight(armBase, "/")
	}
	timeout := time.Duration(intValue(src.Config["timeout_seconds"], 45)) * time.Second
	if timeout < 5*time.Second {
		timeout = 5 * time.Second
	}
	if timeout > 3*time.Minute {
		timeout = 3 * time.Minute
	}
	opts := EntraOptions{
		TenantID:               tenantID,
		ClientID:               clientID,
		ClientSecret:           src.Credentials["client_secret"],
		ClientCertPEM:          src.Credentials["client_certificate_pem"],
		ClientKeyPEM:           src.Credentials["client_private_key_pem"],
		CloudEnv:               env,
		TokenURL:               tokenURL,
		GraphBaseURL:           graphBaseURL,
		GraphResource:          graphResource,
		ARMTokenURL:            armTokenURL,
		ARMBaseURL:             armBaseURL,
		ARMResource:            armResource,
		Timeout:                timeout,
		CollectPIM:             boolDefault(src.Config["collect_pim"], true),
		CollectCA:              boolDefault(src.Config["collect_conditional_access"], true),
		CollectRBAC:            boolDefault(src.Config["collect_azure_rbac"], true),
		CollectIntune:          boolDefault(src.Config["collect_intune"], true),
		CollectAppGrants:       boolDefault(src.Config["collect_app_grants"], true),
		CollectFederation:      boolDefault(src.Config["collect_federation"], true),
		CollectExternalTenants: boolDefault(src.Config["collect_external_tenants"], true),
	}
	if opts.ClientSecret == "" && (opts.ClientCertPEM == "" || opts.ClientKeyPEM == "") {
		return EntraOptions{}, errors.New("entra_directory requires a client secret or certificate private key")
	}
	return opts, nil
}

func boolDefault(v any, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return boolValue(v)
}

type oauthClient struct {
	opts  EntraOptions
	http  *http.Client
	mu    sync.Mutex
	cache map[string]oauthToken
}

type oauthToken struct {
	Value     string
	ExpiresAt time.Time
}

func newOAuthClient(opts EntraOptions) *oauthClient {
	return &oauthClient{
		opts:  opts,
		http:  &http.Client{Timeout: opts.Timeout},
		cache: map[string]oauthToken{},
	}
}

func (c *oauthClient) accessToken(ctx context.Context, tokenURL, resource string) (string, error) {
	cacheKey := tokenURL + "|" + resource
	c.mu.Lock()
	cached, ok := c.cache[cacheKey]
	c.mu.Unlock()
	if ok && cached.Value != "" && time.Until(cached.ExpiresAt) > 30*time.Second {
		return cached.Value, nil
	}
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", c.opts.ClientID)
	form.Set("scope", strings.TrimRight(resource, "/")+"/.default")
	if c.opts.ClientSecret != "" {
		form.Set("client_secret", c.opts.ClientSecret)
	} else {
		assertion, err := clientAssertion(c.opts, tokenURL)
		if err != nil {
			return "", err
		}
		form.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
		form.Set("client_assertion", assertion)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &e)
		msg := strings.TrimSpace(e.Error)
		if e.Description != "" {
			if msg != "" {
				msg += ": "
			}
			msg += e.Description
		}
		if msg == "" {
			msg = resp.Status
		}
		return "", fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, truncatePlain(msg, 600))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("parse token response: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("token endpoint returned an empty access token")
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 300
	}
	c.mu.Lock()
	c.cache[cacheKey] = oauthToken{Value: out.AccessToken, ExpiresAt: time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)}
	c.mu.Unlock()
	return out.AccessToken, nil
}

func clientAssertion(opts EntraOptions, audience string) (string, error) {
	certBlock, _ := pem.Decode([]byte(opts.ClientCertPEM))
	if certBlock == nil {
		return "", errors.New("client_certificate_pem is not valid PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return "", fmt.Errorf("parse client certificate: %w", err)
	}
	keyBlock, _ := pem.Decode([]byte(opts.ClientKeyPEM))
	if keyBlock == nil {
		return "", errors.New("client_private_key_pem is not valid PEM")
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes); err == nil {
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("client private key must be RSA")
		}
	} else if parsed, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes); err == nil {
		key = parsed
	} else {
		return "", fmt.Errorf("parse client private key: %w", err)
	}
	now := time.Now()
	jtiBytes := make([]byte, 16)
	if _, err := rand.Read(jtiBytes); err != nil {
		return "", err
	}
	header, err := json.Marshal(map[string]any{
		"alg": "RS256",
		"typ": "JWT",
		"x5t": base64.RawURLEncoding.EncodeToString(sha1Sum(cert.Raw)),
	})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"aud": audience,
		"exp": now.Add(10 * time.Minute).Unix(),
		"iss": opts.ClientID,
		"jti": hex.EncodeToString(jtiBytes),
		"nbf": now.Add(-time.Minute).Unix(),
		"sub": opts.ClientID,
	})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func sha1Sum(data []byte) []byte {
	sum := sha1.Sum(data)
	return sum[:]
}

type graphClient struct {
	http     *http.Client
	oauth    *oauthClient
	baseURL  string
	resource string
}

type graphError struct {
	Status  int
	Code    string
	Message string
}

func (e *graphError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("graph %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("graph %d: %s", e.Status, e.Message)
}

func (g *graphClient) endpoint(pathOrURL string) string {
	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		return pathOrURL
	}
	if !strings.HasPrefix(pathOrURL, "/") {
		pathOrURL = "/" + pathOrURL
	}
	return strings.TrimRight(g.baseURL, "/") + pathOrURL
}

func (g *graphClient) request(ctx context.Context, method, pathOrURL string, body any, out any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	endpoint := g.endpoint(pathOrURL)
	for attempt := 0; attempt < 4; attempt++ {
		token, err := g.oauth.accessToken(ctx, g.oauth.opts.TokenURL, g.resource)
		if err != nil {
			return err
		}
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := g.http.Do(req)
		if err != nil {
			if attempt < 3 && ctx.Err() == nil {
				time.Sleep(time.Duration(attempt+1) * 400 * time.Millisecond)
				continue
			}
			return err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode <= 504) {
			if attempt < 3 {
				wait := time.Duration(attempt+1) * 500 * time.Millisecond
				if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
					wait = time.Duration(seconds) * time.Second
					if wait > 10*time.Second {
						wait = 10 * time.Second
					}
				}
				time.Sleep(wait)
				continue
			}
		}
		if resp.StatusCode/100 != 2 {
			ge := &graphError{Status: resp.StatusCode, Message: resp.Status}
			var apiErr struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(raw, &apiErr) == nil {
				ge.Code = apiErr.Error.Code
				if apiErr.Error.Message != "" {
					ge.Message = truncatePlain(apiErr.Error.Message, 600)
				}
			}
			return ge
		}
		if out != nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("decode graph response: %w", err)
			}
		}
		return nil
	}
	return errors.New("graph request exceeded retry limit")
}

type graphPage struct {
	Value     []json.RawMessage `json:"value"`
	NextLink  string            `json:"@odata.nextLink"`
	DeltaLink string            `json:"@odata.deltaLink"`
}

type graphCredential struct {
	DisplayName string `json:"displayName"`
	EndDateTime string `json:"endDateTime"`
	KeyID       string `json:"keyId"`
}

type graphApp struct {
	ID                     string            `json:"id"`
	AppID                  string            `json:"appId"`
	DisplayName            string            `json:"displayName"`
	Homepage               string            `json:"homepage"`
	SignInAudience         string            `json:"signInAudience"`
	RequiredResourceAccess []json.RawMessage `json:"requiredResourceAccess"`
	PasswordCredentials    []graphCredential `json:"passwordCredentials"`
	KeyCredentials         []graphCredential `json:"keyCredentials"`
	Web                    struct {
		RedirectURIs []string `json:"redirectUris"`
	} `json:"web"`
	SPA struct {
		RedirectURIs []string `json:"redirectUris"`
	} `json:"spa"`
	PublicClient struct {
		RedirectURIs []string `json:"redirectUris"`
	} `json:"publicClient"`
}

type entraSPRow struct {
	ID             string
	AppID          string
	DisplayName    string
	Type           string
	AccountEnabled *bool
	HomeTenant     string
	SignInAudience string
	Publisher      string
	Tags           []string
}

type graphCollection struct {
	Items     []json.RawMessage
	Deleted   []json.RawMessage
	DeltaLink string
}

func (g *graphClient) collection(ctx context.Context, pathOrURL string) (*graphCollection, error) {
	out := &graphCollection{}
	next := g.endpoint(pathOrURL)
	for page := 0; page < 2000; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var body graphPage
		if err := g.request(ctx, http.MethodGet, next, nil, &body); err != nil {
			return nil, err
		}
		for _, raw := range body.Value {
			var removed struct {
				Removed json.RawMessage `json:"@removed"`
			}
			if json.Unmarshal(raw, &removed) == nil && len(removed.Removed) > 0 {
				out.Deleted = append(out.Deleted, raw)
			} else {
				out.Items = append(out.Items, raw)
			}
			if len(out.Items)+len(out.Deleted) > 300000 {
				return nil, errors.New("graph collection exceeded 300000 records")
			}
		}
		if body.NextLink != "" {
			next = body.NextLink
			continue
		}
		out.DeltaLink = body.DeltaLink
		return out, nil
	}
	return nil, errors.New("graph collection exceeded pagination limit")
}

func (g *graphClient) deltaCollection(ctx context.Context, name, initialURL, cursorLink string, full bool) (items, deleted []json.RawMessage, deltaLink string, usedFull bool, err error) {
	start := cursorLink
	if full || start == "" {
		start = initialURL
		usedFull = true
	}
	col, err := g.collection(ctx, start)
	if err == nil {
		return col.Items, col.Deleted, col.DeltaLink, usedFull, nil
	}
	if !usedFull {
		// Delta tokens expire or state becomes invalid: resync the resource from
		// scratch instead of failing the whole directory snapshot.
		col, err2 := g.collection(ctx, initialURL)
		if err2 != nil {
			return nil, nil, "", true, err2
		}
		return col.Items, col.Deleted, col.DeltaLink, true, nil
	}
	var ge *graphError
	if errors.As(err, &ge) && (ge.Status == http.StatusBadRequest || ge.Status == http.StatusNotFound) && !strings.Contains(initialURL, "/delta") {
		return nil, nil, "", true, err
	}
	// Some tenants/Graph versions do not expose /delta for a resource. Fall
	// back to the plain collection while keeping the failure visible in logs
	// only if the plain collection also fails.
	plain := strings.Replace(initialURL, "/delta", "", 1)
	if plain != initialURL {
		if col, err2 := g.collection(ctx, plain); err2 == nil {
			return col.Items, nil, "", true, nil
		}
	}
	return nil, nil, "", true, err
}

const (
	usersDeltaSelect   = "id,userPrincipalName,displayName,accountEnabled,onPremisesImmutableId,onPremisesSecurityIdentifier,onPremisesSyncEnabled,userType,department,jobTitle,mail"
	groupsDeltaSelect  = "id,displayName,mailEnabled,securityEnabled,groupTypes,onPremisesSyncEnabled,onPremisesSecurityIdentifier"
	spDeltaSelect      = "id,appId,displayName,servicePrincipalType,accountEnabled,appOwnerOrganizationId,signInAudience,verifiedPublisher,tags"
	appsDeltaSelect    = "id,appId,displayName,homepage,signInAudience,requiredResourceAccess,passwordCredentials,keyCredentials,web,spa,publicClient"
	devicesDeltaSelect = "id,deviceId,displayName,operatingSystem,operatingSystemVersion,accountEnabled,trustType,isManaged,isCompliant,managementType,onPremisesSyncEnabled,alternativeNames,manufacturer,model,approximateLastSignInDateTime"
)

func TestEntra(ctx context.Context, src SourceRuntime) (map[string]any, error) {
	opts, err := ParseEntraOptions(src)
	if err != nil {
		return nil, err
	}
	oauth := newOAuthClient(opts)
	graph := &graphClient{http: oauth.http, oauth: oauth, baseURL: opts.GraphBaseURL, resource: opts.GraphResource}
	var org struct {
		ID              string `json:"id"`
		DisplayName     string `json:"displayName"`
		VerifiedDomains []struct {
			Name string `json:"name"`
		} `json:"verifiedDomains"`
	}
	if err := graph.request(ctx, http.MethodGet, "/organization?$select=id,displayName,verifiedDomains", nil, &org); err != nil {
		return nil, err
	}
	if org.ID == "" {
		org.ID = opts.TenantID
	}
	domains := make([]string, 0, len(org.VerifiedDomains))
	for _, domain := range org.VerifiedDomains {
		domains = appendUnique(domains, domain.Name)
	}
	return map[string]any{
		"tenant_id":    org.ID,
		"display_name": org.DisplayName,
		"domains":      domains,
		"environment":  opts.CloudEnv,
	}, nil
}

func CollectEntra(ctx context.Context, src SourceRuntime, full bool) (*EntraSnapshot, error) {
	started := time.Now().UTC()
	opts, err := ParseEntraOptions(src)
	if err != nil {
		return nil, err
	}
	oauth := newOAuthClient(opts)
	graph := &graphClient{http: oauth.http, oauth: oauth, baseURL: opts.GraphBaseURL, resource: opts.GraphResource}
	snap := &EntraSnapshot{
		TenantID:                  opts.TenantID,
		CloudEnvironment:          opts.CloudEnv,
		Full:                      full || len(src.Cursor) == 0,
		FullResources:             map[string]bool{},
		Complete:                  true,
		StartedAt:                 started,
		Identities:                make([]EntraIdentity, 0, 128),
		Apps:                      make([]EntraApp, 0, 64),
		Devices:                   make([]EntraDevice, 0, 64),
		PIMAssignments:            make([]EntraPIMAssignment, 0),
		ConditionalAccessPolicies: make([]EntraConditionalAccessPolicy, 0),
		RBACAssignments:           make([]EntraRBACAssignment, 0),
		AppGrants:                 make([]EntraAppPermissionGrant, 0),
		FederationConfigs:         make([]EntraFederationConfig, 0),
		ExternalTenants:           make([]EntraExternalTenant, 0),
		IntuneRecords:             make([]EntraIntuneRecord, 0),
		Cursor:                    map[string]any{},
	}
	if full {
		snap.Full = true
	}

	orgOK := true
	var org struct {
		ID              string `json:"id"`
		DisplayName     string `json:"displayName"`
		VerifiedDomains []struct {
			Name string `json:"name"`
		} `json:"verifiedDomains"`
	}
	if err := graph.request(ctx, http.MethodGet, "/organization?$select=id,displayName,verifiedDomains", nil, &org); err == nil {
		snap.TenantID = firstNonEmpty(org.ID, opts.TenantID)
		snap.DisplayName = org.DisplayName
		for _, domain := range org.VerifiedDomains {
			snap.VerifiedDomains = appendUnique(snap.VerifiedDomains, domain.Name)
		}
	} else {
		orgOK = false
		var domains struct {
			Value []struct {
				ID         string `json:"id"`
				IsVerified bool   `json:"isVerified"`
			} `json:"value"`
		}
		if err2 := graph.request(ctx, http.MethodGet, "/domains?$select=id,isVerified", nil, &domains); err2 == nil {
			for _, domain := range domains.Value {
				if domain.IsVerified {
					snap.VerifiedDomains = appendUnique(snap.VerifiedDomains, domain.ID)
				}
			}
		}
	}

	identityIndex := map[string]int{}
	addIdentity := func(identity EntraIdentity) {
		if identity.ObjectID == "" {
			return
		}
		if idx, ok := identityIndex[identity.ObjectID]; ok {
			existing := &snap.Identities[idx]
			existing.Roles = mergeUnique(existing.Roles, identity.Roles...)
			existing.Groups = mergeUnique(existing.Groups, identity.Groups...)
			existing.GroupIDs = mergeUnique(existing.GroupIDs, identity.GroupIDs...)
			if existing.DisplayName == "" {
				existing.DisplayName = identity.DisplayName
			}
			if existing.UPN == "" {
				existing.UPN = identity.UPN
			}
			return
		}
		identityIndex[identity.ObjectID] = len(snap.Identities)
		snap.Identities = append(snap.Identities, identity)
	}

	// Users delta.
	userItems, userDeleted, userDelta, userFull, err := graph.deltaCollection(ctx,
		"users", "/users/delta?$select="+usersDeltaSelect, stringCursor(src.Cursor["users"]), full)
	if err != nil {
		return nil, fmt.Errorf("entra users: %w", err)
	}
	snap.FullResources["users"] = userFull
	if userDelta != "" {
		snap.Cursor["users"] = userDelta
	}
	for _, raw := range userDeleted {
		if id := graphItemID(raw); id != "" {
			snap.Deleted = append(snap.Deleted, EntityRef{Kind: "identity_principal", Key: id, KeyKind: "object_id"})
		}
	}
	for _, raw := range userItems {
		var u struct {
			ID                           string `json:"id"`
			UPN                          string `json:"userPrincipalName"`
			DisplayName                  string `json:"displayName"`
			AccountEnabled               *bool  `json:"accountEnabled"`
			OnPremisesImmutableID        string `json:"onPremisesImmutableId"`
			OnPremisesSecurityIdentifier string `json:"onPremisesSecurityIdentifier"`
			OnPremisesSyncEnabled        *bool  `json:"onPremisesSyncEnabled"`
			UserType                     string `json:"userType"`
			Department                   string `json:"department"`
			JobTitle                     string `json:"jobTitle"`
			Mail                         string `json:"mail"`
		}
		if json.Unmarshal(raw, &u) != nil || u.ID == "" {
			continue
		}
		origin := "cloud"
		if strings.EqualFold(u.UserType, "Guest") {
			origin = "guest"
		} else if (u.OnPremisesSyncEnabled != nil && *u.OnPremisesSyncEnabled) || u.OnPremisesImmutableID != "" || u.OnPremisesSecurityIdentifier != "" {
			origin = "ad_synced"
		} else if u.UserType != "" && !strings.EqualFold(u.UserType, "Member") {
			origin = "external"
		}
		addIdentity(EntraIdentity{
			ObjectID:              u.ID,
			IdentityKind:          "user",
			Origin:                origin,
			UPN:                   strings.ToLower(strings.TrimSpace(u.UPN)),
			DisplayName:           strings.TrimSpace(u.DisplayName),
			AccountEnabled:        u.AccountEnabled,
			OnPremisesImmutableID: strings.TrimSpace(u.OnPremisesImmutableID),
			OnPremisesSID:         strings.TrimSpace(u.OnPremisesSecurityIdentifier),
			ExternalAccess:        guestAccess(u.UserType),
			Extra: map[string]any{
				"user_type":    u.UserType,
				"department":   u.Department,
				"job_title":    u.JobTitle,
				"mail":         u.Mail,
				"sync_enabled": u.OnPremisesSyncEnabled,
			},
		})
	}

	// Groups delta.
	groupItems, groupDeleted, groupDelta, groupFull, err := graph.deltaCollection(ctx,
		"groups", "/groups/delta?$select="+groupsDeltaSelect, stringCursor(src.Cursor["groups"]), full)
	if err != nil {
		return nil, fmt.Errorf("entra groups: %w", err)
	}
	snap.FullResources["groups"] = groupFull
	if groupDelta != "" {
		snap.Cursor["groups"] = groupDelta
	}
	for _, raw := range groupDeleted {
		if id := graphItemID(raw); id != "" {
			snap.Deleted = append(snap.Deleted, EntityRef{Kind: "identity_principal", Key: id, KeyKind: "object_id"})
		}
	}
	groupNames := map[string]string{}
	for _, raw := range groupItems {
		var g struct {
			ID                           string   `json:"id"`
			DisplayName                  string   `json:"displayName"`
			MailEnabled                  bool     `json:"mailEnabled"`
			SecurityEnabled              bool     `json:"securityEnabled"`
			GroupTypes                   []string `json:"groupTypes"`
			OnPremisesSyncEnabled        *bool    `json:"onPremisesSyncEnabled"`
			OnPremisesSecurityIdentifier string   `json:"onPremisesSecurityIdentifier"`
		}
		if json.Unmarshal(raw, &g) != nil || g.ID == "" {
			continue
		}
		groupNames[g.ID] = g.DisplayName
		origin := "cloud"
		if (g.OnPremisesSyncEnabled != nil && *g.OnPremisesSyncEnabled) || g.OnPremisesSecurityIdentifier != "" {
			origin = "ad_synced"
		}
		addIdentity(EntraIdentity{
			ObjectID:      g.ID,
			IdentityKind:  "group",
			Origin:        origin,
			DisplayName:   strings.TrimSpace(g.DisplayName),
			OnPremisesSID: strings.TrimSpace(g.OnPremisesSecurityIdentifier),
			Extra: map[string]any{
				"mail_enabled":     g.MailEnabled,
				"security_enabled": g.SecurityEnabled,
				"group_types":      g.GroupTypes,
			},
		})
	}

	// Group membership is optional because some tenants grant group listing but
	// not member enumeration. A failure leaves membership explicitly missing.
	groupMembershipOK := false
	if len(groupNames) > 0 {
		items, err := graph.collection(ctx, "/groups?$select=id&$expand=members($select=id)")
		if err == nil {
			groupMembershipOK = true
			for _, raw := range items.Items {
				var g struct {
					ID      string `json:"id"`
					Members []struct {
						ID string `json:"id"`
					} `json:"members"`
				}
				if json.Unmarshal(raw, &g) != nil {
					continue
				}
				for _, member := range g.Members {
					if idx, ok := identityIndex[member.ID]; ok {
						snap.Identities[idx].GroupIDs = mergeUnique(snap.Identities[idx].GroupIDs, g.ID)
						if name := groupNames[g.ID]; name != "" {
							snap.Identities[idx].Groups = mergeUnique(snap.Identities[idx].Groups, name)
						}
					}
				}
			}
		}
	}

	// Service principals delta: managed identities become identity principals;
	// the remaining service principals join application registrations by appId.
	spItems, spDeleted, spDelta, spFull, err := graph.deltaCollection(ctx,
		"servicePrincipals", "/servicePrincipals/delta?$select="+spDeltaSelect, stringCursor(src.Cursor["servicePrincipals"]), full)
	if err != nil {
		return nil, fmt.Errorf("entra service principals: %w", err)
	}
	snap.FullResources["servicePrincipals"] = spFull
	if spDelta != "" {
		snap.Cursor["servicePrincipals"] = spDelta
	}
	for _, raw := range spDeleted {
		if id := graphItemID(raw); id != "" {
			kind := "app_sp"
			if idx, ok := identityIndex[id]; ok && snap.Identities[idx].IdentityKind == "managed_identity" {
				kind = "identity_principal"
			}
			snap.Deleted = append(snap.Deleted, EntityRef{Kind: kind, Key: id, KeyKind: "service_principal_id"})
		}
	}
	spByAppID := map[string]entraSPRow{}
	for _, raw := range spItems {
		var sp struct {
			ID                     string `json:"id"`
			AppID                  string `json:"appId"`
			DisplayName            string `json:"displayName"`
			ServicePrincipalType   string `json:"servicePrincipalType"`
			AccountEnabled         *bool  `json:"accountEnabled"`
			AppOwnerOrganizationID string `json:"appOwnerOrganizationId"`
			SignInAudience         string `json:"signInAudience"`
			VerifiedPublisher      struct {
				DisplayName string `json:"displayName"`
			} `json:"verifiedPublisher"`
			Tags []string `json:"tags"`
		}
		if json.Unmarshal(raw, &sp) != nil || sp.ID == "" {
			continue
		}
		if strings.EqualFold(sp.ServicePrincipalType, "ManagedIdentity") {
			addIdentity(EntraIdentity{
				ObjectID:       sp.ID,
				IdentityKind:   "managed_identity",
				Origin:         "cloud",
				DisplayName:    strings.TrimSpace(sp.DisplayName),
				AccountEnabled: sp.AccountEnabled,
				Extra: map[string]any{
					"app_id":                 sp.AppID,
					"service_principal_type": sp.ServicePrincipalType,
					"tags":                   sp.Tags,
					"home_tenant_id":         sp.AppOwnerOrganizationID,
				},
			})
			continue
		}
		spByAppID[strings.ToLower(sp.AppID)] = entraSPRow{
			ID: sp.ID, AppID: sp.AppID, DisplayName: sp.DisplayName, Type: sp.ServicePrincipalType,
			AccountEnabled: sp.AccountEnabled, HomeTenant: sp.AppOwnerOrganizationID,
			SignInAudience: sp.SignInAudience, Publisher: sp.VerifiedPublisher.DisplayName, Tags: sp.Tags,
		}
	}

	appItems, appDeleted, appDelta, appFull, err := graph.deltaCollection(ctx,
		"applications", "/applications/delta?$select="+appsDeltaSelect, stringCursor(src.Cursor["applications"]), full)
	if err != nil {
		return nil, fmt.Errorf("entra applications: %w", err)
	}
	snap.FullResources["applications"] = appFull
	if appDelta != "" {
		snap.Cursor["applications"] = appDelta
	}
	for _, raw := range appDeleted {
		if id := graphItemID(raw); id != "" {
			snap.Deleted = append(snap.Deleted, EntityRef{Kind: "app_sp", Key: id, KeyKind: "registration_id"})
		}
	}
	appByAppID := map[string]graphApp{}
	for _, raw := range appItems {
		var app graphApp
		if json.Unmarshal(raw, &app) != nil || app.AppID == "" {
			continue
		}
		appByAppID[strings.ToLower(app.AppID)] = app
	}
	grantsByClient := map[string][]map[string]any{}
	grantsOK := false
	if grantItems, err := graph.collection(ctx, "/oauth2PermissionGrants?$select=clientId,consentType,scope,resourceId"); err == nil {
		grantsOK = true
		for _, raw := range grantItems.Items {
			var grant struct {
				ClientID    string `json:"clientId"`
				ConsentType string `json:"consentType"`
				Scope       string `json:"scope"`
				ResourceID  string `json:"resourceId"`
			}
			if json.Unmarshal(raw, &grant) != nil || grant.ClientID == "" {
				continue
			}
			grantsByClient[grant.ClientID] = append(grantsByClient[grant.ClientID], map[string]any{
				"consent_type": grant.ConsentType,
				"scope":        grant.Scope,
				"resource_id":  grant.ResourceID,
			})
		}
	}
	appIDs := map[string]bool{}
	for appID := range appByAppID {
		appIDs[appID] = true
	}
	for appID := range spByAppID {
		appIDs[appID] = true
	}
	for appID := range appIDs {
		sp := spByAppID[appID]
		app := appByAppID[appID]
		displayName := firstNonEmpty(app.DisplayName, sp.DisplayName)
		consentState := "not_consented"
		grants := grantsByClient[sp.ID]
		for _, grant := range grants {
			if ct, _ := grant["consent_type"].(string); strings.EqualFold(ct, "AllPrincipals") {
				consentState = "admin_consented"
				break
			}
			if ct, _ := grant["consent_type"].(string); ct != "" {
				consentState = "user_consented"
			}
		}
		credStatus, credExpiry := credentialState(app.PasswordCredentials, app.KeyCredentials)
		redirects := make([]string, 0, 8)
		for _, uri := range append(append(abs(app.Web.RedirectURIs), app.SPA.RedirectURIs...), app.PublicClient.RedirectURIs...) {
			if uri != "" {
				redirects = mergeUnique(redirects, uri)
			}
		}
		permissions := map[string]any{
			"delegated_grants":               grants,
			"required_resource_access_count": len(app.RequiredResourceAccess),
		}
		for _, grant := range grants {
			consentType, _ := grant["consent_type"].(string)
			scope, _ := grant["scope"].(string)
			resourceID, _ := grant["resource_id"].(string)
			snap.AppGrants = append(snap.AppGrants, EntraAppPermissionGrant{
				GrantKind:   "delegated",
				AppID:       firstNonEmpty(app.AppID, sp.AppID, appID),
				ClientID:    sp.ID,
				ResourceID:  resourceID,
				Permission:  scope,
				ConsentType: consentType,
			})
		}
		snap.Apps = append(snap.Apps, EntraApp{
			AppID:                firstNonEmpty(app.AppID, sp.AppID, appID),
			DisplayName:          displayName,
			RegistrationObjectID: app.ID,
			ServicePrincipalID:   sp.ID,
			HomeTenantID:         sp.HomeTenant,
			AppSubtype:           appSubtype(app.ID != "", sp.Type),
			Publisher:            sp.Publisher,
			PermissionsSummary:   permissions,
			ConsentState:         consentState,
			CredentialStatus:     credStatus,
			CredentialExpiresAt:  credExpiry,
			RedirectURIs:         redirects,
			Extra: map[string]any{
				"homepage":                   app.Homepage,
				"sign_in_audience":           firstNonEmpty(app.SignInAudience, sp.SignInAudience),
				"service_principal_type":     sp.Type,
				"account_enabled":            sp.AccountEnabled,
				"tags":                       sp.Tags,
				"permission_grants_complete": grantsOK,
			},
		})
	}
	if len(appByAppID) > 0 {
		if names, err := fetchAppOwners(ctx, graph, appByAppID); err == nil {
			ownerByApp := map[string][]string{}
			for appID, row := range appByAppID {
				if len(names[row.ID]) > 0 {
					ownerByApp[appID] = names[row.ID]
				}
			}
			for i := range snap.Apps {
				if owners := ownerByApp[strings.ToLower(snap.Apps[i].AppID)]; len(owners) > 0 {
					snap.Apps[i].Owners = owners
				}
			}
		}
	}

	// Devices delta.
	deviceItems, deviceDeleted, deviceDelta, deviceFull, err := graph.deltaCollection(ctx,
		"devices", "/devices/delta?$select="+devicesDeltaSelect, stringCursor(src.Cursor["devices"]), full)
	if err != nil {
		return nil, fmt.Errorf("entra devices: %w", err)
	}
	snap.FullResources["devices"] = deviceFull
	if deviceDelta != "" {
		snap.Cursor["devices"] = deviceDelta
	}
	for _, raw := range deviceDeleted {
		if id := graphItemID(raw); id != "" {
			snap.Deleted = append(snap.Deleted, EntityRef{Kind: "device", Key: id, KeyKind: "object_id"})
		}
	}
	azureDeviceIndex := map[string]int{}
	for _, raw := range deviceItems {
		var device struct {
			ID                     string   `json:"id"`
			DeviceID               string   `json:"deviceId"`
			DisplayName            string   `json:"displayName"`
			OperatingSystem        string   `json:"operatingSystem"`
			OperatingSystemVersion string   `json:"operatingSystemVersion"`
			AccountEnabled         *bool    `json:"accountEnabled"`
			TrustType              string   `json:"trustType"`
			IsManaged              *bool    `json:"isManaged"`
			IsCompliant            *bool    `json:"isCompliant"`
			ManagementType         string   `json:"managementType"`
			OnPremisesSyncEnabled  *bool    `json:"onPremisesSyncEnabled"`
			AlternativeNames       []string `json:"alternativeNames"`
			Manufacturer           string   `json:"manufacturer"`
			Model                  string   `json:"model"`
			ApproxLastSignIn       string   `json:"approximateLastSignInDateTime"`
		}
		if json.Unmarshal(raw, &device) != nil || device.DeviceID == "" {
			continue
		}
		joinType := mapDeviceJoinType(device.TrustType)
		managed := ""
		if device.IsManaged != nil && *device.IsManaged {
			managed = "managed"
		} else if device.ManagementType != "" {
			managed = strings.ToLower(device.ManagementType)
		} else if device.IsManaged != nil {
			managed = "unmanaged"
		}
		compliance := ""
		if device.IsCompliant != nil {
			if *device.IsCompliant {
				compliance = "compliant"
			} else {
				compliance = "noncompliant"
			}
		}
		idx := len(snap.Devices)
		if device.ID != "" {
			azureDeviceIndex[strings.ToLower(strings.TrimSpace(device.ID))] = idx
		}
		if device.DeviceID != "" {
			azureDeviceIndex[strings.ToLower(strings.TrimSpace(device.DeviceID))] = idx
		}
		snap.Devices = append(snap.Devices, EntraDevice{
			DeviceID:         device.DeviceID,
			DisplayName:      strings.TrimSpace(device.DisplayName),
			JoinType:         joinType,
			ManagementState:  managed,
			ComplianceState:  compliance,
			Hostname:         strings.TrimSpace(device.DisplayName),
			OnPremisesSync:   device.OnPremisesSyncEnabled != nil && *device.OnPremisesSyncEnabled,
			OnPremisesSID:    alternativeNameSID(device.AlternativeNames),
			AlternativeNames: device.AlternativeNames,
			Extra: map[string]any{
				"object_id":        device.ID,
				"operating_system": device.OperatingSystem,
				"os_version":       device.OperatingSystemVersion,
				"trust_type":       device.TrustType,
				"manufacturer":     device.Manufacturer,
				"model":            device.Model,
				"last_sign_in":     device.ApproxLastSignIn,
				"account_enabled":  device.AccountEnabled,
			},
		})
	}

	capabilities := make([]CapabilityResult, 0, 6)
	snap.Full = snap.FullResources["users"] &&
		snap.FullResources["groups"] &&
		snap.FullResources["servicePrincipals"] &&
		snap.FullResources["applications"] &&
		snap.FullResources["devices"]
	directoryError := ""
	if !orgOK {
		directoryError = "organization metadata unavailable; check Organization.Read.All / Directory.Read.All"
	}
	// Directory roles are part of the base directory when the permission is
	// available; failure does not discard users/groups/apps/devices.
	roleCount := 0
	if roleItems, err := graph.collection(ctx, "/directoryRoles?$expand=members($select=id,displayName,userPrincipalName)"); err == nil {
		for _, raw := range roleItems.Items {
			var role struct {
				DisplayName string `json:"displayName"`
				Members     []struct {
					ID string `json:"id"`
				} `json:"members"`
			}
			if json.Unmarshal(raw, &role) != nil {
				continue
			}
			roleCount++
			for _, member := range role.Members {
				if idx, ok := identityIndex[member.ID]; ok {
					snap.Identities[idx].Roles = mergeUnique(snap.Identities[idx].Roles, role.DisplayName)
				}
			}
		}
	} else if !strings.Contains(strings.ToLower(err.Error()), "403") {
		directoryError = err.Error()
	}
	directoryDetail := map[string]any{
		"users":                      len(userItems),
		"groups":                     len(groupItems),
		"service_principals":         len(spItems),
		"applications":               len(appItems),
		"devices":                    len(deviceItems),
		"directory_roles":            roleCount,
		"group_membership_collected": groupMembershipOK,
		"oauth_grants_collected":     grantsOK,
	}
	if directoryError != "" {
		directoryDetail["warning"] = directoryError
	}
	directoryState := "ready"
	if len(userItems)+len(groupItems)+len(spItems)+len(appItems)+len(deviceItems) == 0 {
		directoryState = "empty"
	}
	capabilities = append(capabilities, CapabilityResult{Key: "entra_directory", State: directoryState, Detail: directoryDetail})

	if opts.CollectPIM {
		capabilities = append(capabilities, collectPIM(ctx, graph, snap, identityIndex))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_pim", State: "unsupported", LastError: "PIM collection disabled in source config"})
	}
	if opts.CollectCA {
		capabilities = append(capabilities, collectConditionalAccess(ctx, graph, snap))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_conditional_access", State: "unsupported", LastError: "Conditional Access collection disabled in source config"})
	}
	if opts.CollectIntune {
		capabilities = append(capabilities, collectIntune(ctx, graph, snap, azureDeviceIndex))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_intune", State: "unsupported", LastError: "Intune collection disabled in source config"})
	}
	if opts.CollectRBAC {
		capabilities = append(capabilities, collectAzureRBAC(ctx, opts, oauth, snap, identityIndex))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_rbac", State: "unsupported", LastError: "Azure RBAC collection disabled in source config"})
	}
	if opts.CollectAppGrants {
		capabilities = append(capabilities, collectAppGrants(ctx, graph, snap, spByAppID))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_app_grants", State: "unsupported", LastError: "Application permission grant collection disabled in source config"})
	}
	if opts.CollectFederation {
		capabilities = append(capabilities, collectFederation(ctx, graph, snap))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_federation", State: "unsupported", LastError: "Federation and sync collection disabled in source config"})
	}
	if opts.CollectExternalTenants {
		capabilities = append(capabilities, collectExternalTenants(ctx, graph, snap))
	} else {
		capabilities = append(capabilities, CapabilityResult{Key: "entra_external_tenants", State: "unsupported", LastError: "External tenant collection disabled in source config"})
	}
	snap.Capabilities = capabilities
	return snap, nil
}

func collectPIM(ctx context.Context, graph *graphClient, snap *EntraSnapshot, identityIndex map[string]int) CapabilityResult {
	result := CapabilityResult{Key: "entra_pim", State: "ready", Detail: map[string]any{}}
	defs, err := graph.collection(ctx, "/roleManagement/directory/roleDefinitions?$select=id,displayName")
	if err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	roleNames := map[string]string{}
	for _, raw := range defs.Items {
		var role struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		}
		if json.Unmarshal(raw, &role) == nil && role.ID != "" {
			roleNames[role.ID] = role.DisplayName
		}
	}
	states := map[string]bool{}
	eligible, active := 0, 0
	types := []struct {
		kind           string
		assignmentType string
	}{
		{"roleEligibilityScheduleInstances", "eligible"},
		{"roleAssignmentScheduleInstances", "active"},
	}
	for _, entry := range types {
		col, err := graph.collection(ctx, "/roleManagement/directory/"+entry.kind+"?$expand=principal($select=id,displayName,userPrincipalName)")
		if err != nil {
			result.State, result.LastError = "error", err.Error()
			return result
		}
		for _, raw := range col.Items {
			var item struct {
				ID               string `json:"id"`
				PrincipalID      string `json:"principalId"`
				RoleDefinitionID string `json:"roleDefinitionId"`
				DirectoryScopeID string `json:"directoryScopeId"`
				StartDateTime    string `json:"startDateTime"`
				EndDateTime      string `json:"endDateTime"`
				Principal        struct {
					ID          string `json:"id"`
					DisplayName string `json:"displayName"`
					UPN         string `json:"userPrincipalName"`
				} `json:"principal"`
			}
			if json.Unmarshal(raw, &item) != nil {
				continue
			}
			principalID := firstNonEmpty(item.PrincipalID, item.Principal.ID)
			if principalID == "" {
				continue
			}
			roleName := firstNonEmpty(roleNames[item.RoleDefinitionID], roleDefinitionGUID(item.RoleDefinitionID))
			display := firstNonEmpty(item.Principal.DisplayName, item.Principal.UPN)
			if idx, ok := identityIndex[principalID]; ok {
				if display == "" {
					display = firstNonEmpty(snap.Identities[idx].DisplayName, snap.Identities[idx].UPN)
				}
				snap.Identities[idx].Roles = mergeUnique(snap.Identities[idx].Roles, roleName)
				if entry.assignmentType == "active" || !states[principalID] {
					snap.Identities[idx].PIMState = entry.assignmentType
				}
			}
			if entry.assignmentType == "eligible" {
				eligible++
			} else {
				active++
			}
			snap.PIMAssignments = append(snap.PIMAssignments, EntraPIMAssignment{
				PrincipalID:      principalID,
				PrincipalDisplay: display,
				RoleDefinitionID: item.RoleDefinitionID,
				RoleName:         roleName,
				AssignmentType:   entry.assignmentType,
				Scope:            strings.TrimSpace(item.DirectoryScopeID),
				StartTime:        parseGraphTime(item.StartDateTime),
				EndTime:          parseGraphTime(item.EndDateTime),
				Extra: map[string]any{
					"instance_id": item.ID,
				},
			})
		}
	}
	result.Detail["eligible_count"] = eligible
	result.Detail["active_count"] = active
	if eligible+active == 0 {
		result.State = "empty"
	}
	return result
}

func roleDefinitionGUID(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.LastIndex(raw, "/"); idx >= 0 && idx < len(raw)-1 {
		return raw[idx+1:]
	}
	return raw
}

func parseGraphTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	parsed = parsed.UTC()
	return &parsed
}

func collectConditionalAccess(ctx context.Context, graph *graphClient, snap *EntraSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "entra_conditional_access", State: "ready", Detail: map[string]any{}}
	col, err := graph.collection(ctx, "/identity/conditionalAccess/policies?$select=id,displayName,state,conditions,grantControls,sessionControls")
	if err != nil {
		var ge *graphError
		if errors.As(err, &ge) && ge.Status == http.StatusBadRequest {
			col, err = graph.collection(ctx, "/identity/conditionalAccess/policies?$select=id,displayName,state")
		}
	}
	if err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	names := make([]string, 0, len(col.Items))
	enabled := 0
	for _, raw := range col.Items {
		var policy struct {
			ID              string         `json:"id"`
			DisplayName     string         `json:"displayName"`
			State           string         `json:"state"`
			Conditions      map[string]any `json:"conditions"`
			GrantControls   map[string]any `json:"grantControls"`
			SessionControls map[string]any `json:"sessionControls"`
		}
		if json.Unmarshal(raw, &policy) != nil {
			continue
		}
		if policy.DisplayName != "" {
			names = append(names, policy.DisplayName)
		}
		if strings.EqualFold(policy.State, "enabled") {
			enabled++
		}
		snap.ConditionalAccessPolicies = append(snap.ConditionalAccessPolicies, EntraConditionalAccessPolicy{
			PolicyID:        policy.ID,
			DisplayName:     policy.DisplayName,
			State:           policy.State,
			Conditions:      summarizeCAConditions(policy.Conditions),
			GrantControls:   summarizeCAGrantControls(policy.GrantControls),
			SessionControls: summarizeCASessionControls(policy.SessionControls),
			TargetSummary:   summarizeCATargets(policy.Conditions),
		})
	}
	result.Detail["count"] = len(col.Items)
	result.Detail["enabled"] = enabled
	if len(names) > 200 {
		names = names[:200]
	}
	result.Detail["policies"] = names
	if len(col.Items) == 0 {
		result.State = "empty"
	}
	return result
}

func caStringSlice(value any) []string {
	list, ok := value.([]any)
	if !ok {
		if direct, ok := value.([]string); ok {
			return cleanStrings(direct, 200, 512)
		}
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, strings.TrimSpace(text))
		}
	}
	return cleanStrings(out, 200, 512)
}

func caMap(value any) map[string]any {
	if m, ok := value.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func summarizeCAConditions(conditions map[string]any) map[string]any {
	if len(conditions) == 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	users := caMap(conditions["users"])
	for _, key := range []string{"includeUsers", "excludeUsers", "includeGroups", "excludeGroups", "includeRoles", "excludeRoles"} {
		if values := caStringSlice(users[key]); len(values) > 0 {
			out["users_"+snakeCase(key)] = values
		}
	}
	apps := caMap(conditions["applications"])
	for _, key := range []string{"includeApplications", "excludeApplications", "includeUserActions", "includeAuthenticationContextClassReferences"} {
		if values := caStringSlice(apps[key]); len(values) > 0 {
			out["applications_"+snakeCase(key)] = values
		}
	}
	platforms := caMap(conditions["platforms"])
	for _, key := range []string{"includePlatforms", "excludePlatforms"} {
		if values := caStringSlice(platforms[key]); len(values) > 0 {
			out["platforms_"+snakeCase(key)] = values
		}
	}
	locations := caMap(conditions["locations"])
	for _, key := range []string{"includeLocations", "excludeLocations"} {
		if values := caStringSlice(locations[key]); len(values) > 0 {
			out["locations_"+snakeCase(key)] = values
		}
	}
	for _, key := range []string{"signInRiskLevels", "userRiskLevels", "servicePrincipalRiskLevels", "clientAppTypes"} {
		if values := caStringSlice(conditions[key]); len(values) > 0 {
			out[snakeCase(key)] = values
		}
	}
	if filter := caMap(conditions["deviceFilter"]); len(filter) > 0 {
		out["device_filter"] = map[string]any{
			"mode": filter["mode"],
			"rule": truncatePlain(stringValue(filter["rule"]), 500),
		}
	}
	return out
}

func summarizeCATargets(conditions map[string]any) map[string]any {
	if len(conditions) == 0 {
		return map[string]any{}
	}
	users := caMap(conditions["users"])
	apps := caMap(conditions["applications"])
	platforms := caMap(conditions["platforms"])
	out := map[string]any{
		"include_users":        len(caStringSlice(users["includeUsers"])),
		"exclude_users":        len(caStringSlice(users["excludeUsers"])),
		"include_groups":       len(caStringSlice(users["includeGroups"])),
		"exclude_groups":       len(caStringSlice(users["excludeGroups"])),
		"include_roles":        len(caStringSlice(users["includeRoles"])),
		"include_applications": len(caStringSlice(apps["includeApplications"])),
		"include_platforms":    caStringSlice(platforms["includePlatforms"]),
		"client_app_types":     caStringSlice(conditions["clientAppTypes"]),
		"sign_in_risk_levels":  caStringSlice(conditions["signInRiskLevels"]),
		"all_users":            len(caStringSlice(users["includeUsers"])) == 0 && len(caStringSlice(users["includeGroups"])) == 0 && len(caStringSlice(users["includeRoles"])) == 0,
	}
	return out
}

func summarizeCAGrantControls(controls map[string]any) map[string]any {
	if len(controls) == 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	if operator, ok := controls["operator"].(string); ok && operator != "" {
		out["operator"] = operator
	}
	for _, key := range []string{"builtInControls", "customAuthenticationFactors", "termsOfUse"} {
		if values := caStringSlice(controls[key]); len(values) > 0 {
			out[snakeCase(key)] = values
		}
	}
	if strength, ok := controls["authenticationStrength"].(map[string]any); ok {
		out["authentication_strength"] = firstNonEmpty(stringValue(strength["displayName"]), stringValue(strength["id"]))
	}
	return out
}

func summarizeCASessionControls(controls map[string]any) map[string]any {
	if len(controls) == 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	for _, key := range []string{"signInFrequency", "persistentBrowser", "cloudAppSecurity", "applicationEnforcedRestrictions", "disableResilienceDefaults", "continuousAccessEvaluation"} {
		if value, ok := controls[key]; ok && value != nil {
			switch v := value.(type) {
			case map[string]any:
				clean := map[string]any{}
				for k, item := range v {
					switch item.(type) {
					case string, bool, float64, int:
						clean[k] = item
					}
				}
				if len(clean) > 0 {
					out[snakeCase(key)] = clean
				}
			case string, bool, float64:
				out[snakeCase(key)] = v
			}
		}
	}
	return out
}

func snakeCase(value string) string {
	var b strings.Builder
	for i, r := range value {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func collectIntune(ctx context.Context, graph *graphClient, snap *EntraSnapshot, deviceIndex map[string]int) CapabilityResult {
	result := CapabilityResult{Key: "entra_intune", State: "ready", Detail: map[string]any{}}
	selectFields := "id,azureADDeviceId,deviceName,complianceState,managedDeviceOwnerType,managementAgent,operatingSystem,userPrincipalName,lastSyncDateTime,serialNumber,manufacturer,model,isEncrypted,managementState,jailBroken"
	col, err := graph.collection(ctx, "/deviceManagement/managedDevices?$select="+selectFields)
	if err != nil {
		var ge *graphError
		if errors.As(err, &ge) && ge.Status == http.StatusBadRequest {
			col, err = graph.collection(ctx, "/deviceManagement/managedDevices?$select=id,azureADDeviceId,deviceName,complianceState,managedDeviceOwnerType,managementAgent,operatingSystem")
		}
	}
	if err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	matched := 0
	for _, raw := range col.Items {
		var md struct {
			ID              string `json:"id"`
			AzureADDeviceID string `json:"azureADDeviceId"`
			DeviceName      string `json:"deviceName"`
			ComplianceState string `json:"complianceState"`
			OwnerType       string `json:"managedDeviceOwnerType"`
			ManagementAgent string `json:"managementAgent"`
			OperatingSystem string `json:"operatingSystem"`
			UPN             string `json:"userPrincipalName"`
			LastSync        string `json:"lastSyncDateTime"`
			SerialNumber    string `json:"serialNumber"`
			Manufacturer    string `json:"manufacturer"`
			Model           string `json:"model"`
			IsEncrypted     *bool  `json:"isEncrypted"`
			ManagementState string `json:"managementState"`
			JailBroken      string `json:"jailBroken"`
		}
		if json.Unmarshal(raw, &md) != nil || md.ID == "" {
			continue
		}
		details := map[string]any{
			"user_principal_name": md.UPN,
			"last_sync_at":        md.LastSync,
			"serial_number":       md.SerialNumber,
			"manufacturer":        md.Manufacturer,
			"model":               md.Model,
			"management_state":    md.ManagementState,
			"jail_broken":         md.JailBroken,
		}
		if md.IsEncrypted != nil {
			details["is_encrypted"] = *md.IsEncrypted
		}
		snap.IntuneRecords = append(snap.IntuneRecords, EntraIntuneRecord{
			ManagedDeviceID: md.ID,
			AzureADDeviceID: strings.TrimSpace(md.AzureADDeviceID),
			DeviceName:      md.DeviceName,
			OwnerType:       md.OwnerType,
			ManagementAgent: md.ManagementAgent,
			OperatingSystem: md.OperatingSystem,
			ComplianceState: md.ComplianceState,
			Details:         details,
		})
		idx, ok := deviceIndex[strings.ToLower(strings.TrimSpace(md.AzureADDeviceID))]
		if !ok {
			continue
		}
		matched++
		snap.Devices[idx].ManagementState = firstNonEmpty(snap.Devices[idx].ManagementState, strings.ToLower(md.ManagementAgent), "managed")
		if md.ComplianceState != "" {
			snap.Devices[idx].ComplianceState = strings.ToLower(md.ComplianceState)
		}
		if snap.Devices[idx].Extra == nil {
			snap.Devices[idx].Extra = map[string]any{}
		}
		snap.Devices[idx].Extra["intune"] = map[string]any{
			"managed_device_id": md.ID,
			"owner_type":        md.OwnerType,
			"management_agent":  md.ManagementAgent,
			"operating_system":  md.OperatingSystem,
		}
	}
	result.Detail["managed_devices"] = len(col.Items)
	result.Detail["matched_devices"] = matched
	if len(col.Items) == 0 {
		result.State = "empty"
	}
	return result
}

func collectAzureRBAC(ctx context.Context, opts EntraOptions, oauth *oauthClient, snap *EntraSnapshot, identityIndex map[string]int) CapabilityResult {
	result := CapabilityResult{Key: "entra_rbac", State: "ready", Detail: map[string]any{}}
	token, err := oauth.accessToken(ctx, opts.ARMTokenURL, opts.ARMResource)
	if err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	arm := &armClient{http: &http.Client{Timeout: opts.Timeout}, base: opts.ARMBaseURL, token: token}
	var subs struct {
		Value []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"value"`
	}
	if err := arm.get(ctx, "/subscriptions?api-version=2022-12-01", &subs); err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	assignmentCount := 0
	roleCache := map[string]string{}
	for _, sub := range subs.Value {
		var assignments struct {
			Value []struct {
				ID               string `json:"id"`
				PrincipalID      string `json:"principalId"`
				RoleDefinitionID string `json:"roleDefinitionId"`
				Scope            string `json:"scope"`
				PrincipalType    string `json:"principalType"`
			} `json:"value"`
		}
		path := "/subscriptions/" + url.PathEscape(sub.ID) + "/providers/Microsoft.Authorization/roleAssignments?api-version=2022-04-01"
		if err := arm.get(ctx, path, &assignments); err != nil {
			result.State, result.LastError = "error", err.Error()
			return result
		}
		for _, assignment := range assignments.Value {
			if strings.TrimSpace(assignment.PrincipalID) == "" {
				continue
			}
			assignmentCount++
			roleName := roleCache[assignment.RoleDefinitionID]
			if roleName == "" {
				roleName = roleDefinitionGUID(assignment.RoleDefinitionID)
				guid := roleName
				var def struct {
					Properties struct {
						RoleName string `json:"roleName"`
					} `json:"properties"`
				}
				if arm.get(ctx, "/providers/Microsoft.Authorization/roleDefinitions/"+url.PathEscape(guid)+"?api-version=2022-04-01", &def) == nil && def.Properties.RoleName != "" {
					roleName = def.Properties.RoleName
				}
				roleCache[assignment.RoleDefinitionID] = roleName
			}
			principalDisplay := ""
			if idx, ok := identityIndex[assignment.PrincipalID]; ok {
				principalDisplay = firstNonEmpty(snap.Identities[idx].DisplayName, snap.Identities[idx].UPN)
				snap.Identities[idx].Roles = mergeUnique(snap.Identities[idx].Roles, roleName)
				if snap.Identities[idx].Extra == nil {
					snap.Identities[idx].Extra = map[string]any{}
				}
				snap.Identities[idx].Extra["azure_rbac"] = appendUniqueStringAny(snap.Identities[idx].Extra["azure_rbac"], sub.DisplayName+": "+roleName)
			}
			scope := firstNonEmpty(assignment.Scope, sub.ID)
			snap.RBACAssignments = append(snap.RBACAssignments, EntraRBACAssignment{
				AssignmentID:     assignment.ID,
				SubscriptionID:   sub.ID,
				SubscriptionName: sub.DisplayName,
				PrincipalID:      assignment.PrincipalID,
				PrincipalDisplay: principalDisplay,
				RoleDefinitionID: assignment.RoleDefinitionID,
				RoleName:         roleName,
				Scope:            scope,
			})
		}
	}
	result.Detail["subscription_count"] = len(subs.Value)
	result.Detail["assignment_count"] = assignmentCount
	if assignmentCount == 0 {
		result.State = "empty"
	}
	return result
}

func collectAppGrants(ctx context.Context, graph *graphClient, snap *EntraSnapshot, spByAppID map[string]entraSPRow) CapabilityResult {
	result := CapabilityResult{Key: "entra_app_grants", State: "ready", Detail: map[string]any{}}
	spRows := make([]entraSPRow, 0, len(spByAppID))
	for _, row := range spByAppID {
		if strings.TrimSpace(row.ID) != "" {
			spRows = append(spRows, row)
		}
	}
	if len(spRows) == 0 {
		result.Detail["application_grants"] = 0
		result.Detail["delegated_grants"] = len(snap.AppGrants)
		if len(snap.AppGrants) == 0 {
			result.State = "empty"
		}
		return result
	}
	if len(spRows) > 200 {
		spRows = spRows[:200]
		result.Detail["truncated"] = true
	}
	type assignmentRow struct {
		ID                  string `json:"id"`
		AppRoleID           string `json:"appRoleId"`
		PrincipalID         string `json:"principalId"`
		PrincipalType       string `json:"principalType"`
		ResourceDisplayName string `json:"resourceDisplayName"`
		ResourceID          string `json:"resourceId"`
	}
	type batchResponse struct {
		Responses []struct {
			ID     string `json:"id"`
			Status int    `json:"status"`
			Body   struct {
				Value []assignmentRow `json:"value"`
			} `json:"body"`
		} `json:"responses"`
	}
	type assignmentList struct {
		Value []assignmentRow `json:"value"`
	}
	resourceIDs := map[string]bool{}
	appendAssignments := func(row entraSPRow, assignments []assignmentRow) {
		for _, assignment := range assignments {
			if assignment.ResourceID != "" {
				resourceIDs[assignment.ResourceID] = true
			}
			snap.AppGrants = append(snap.AppGrants, EntraAppPermissionGrant{
				GrantID:         assignment.ID,
				GrantKind:       "application",
				AppID:           row.AppID,
				ClientID:        row.ID,
				ResourceID:      assignment.ResourceID,
				ResourceDisplay: assignment.ResourceDisplayName,
				PrincipalID:     assignment.PrincipalID,
				PrincipalType:   assignment.PrincipalType,
				Permission:      assignment.AppRoleID,
				AppRoleID:       assignment.AppRoleID,
			})
		}
	}
	failed := 0
	for start := 0; start < len(spRows); start += 20 {
		end := start + 20
		if end > len(spRows) {
			end = len(spRows)
		}
		requests := make([]map[string]any, 0, end-start)
		for i, row := range spRows[start:end] {
			requests = append(requests, map[string]any{
				"id":     strconv.Itoa(i + 1),
				"method": "GET",
				"url":    "/servicePrincipals/" + url.PathEscape(row.ID) + "/appRoleAssignments?$select=id,appRoleId,principalId,principalType,resourceDisplayName,resourceId",
			})
		}
		var resp batchResponse
		if err := graph.request(ctx, http.MethodPost, "/$batch", map[string]any{"requests": requests}, &resp); err != nil {
			var ge *graphError
			if !errors.As(err, &ge) || ge.Status != http.StatusBadRequest {
				failed += end - start
				continue
			}
			for _, row := range spRows[start:end] {
				var list assignmentList
				path := "/servicePrincipals/" + url.PathEscape(row.ID) + "/appRoleAssignments?$select=id,appRoleId,principalId,principalType,resourceId"
				if fallbackErr := graph.request(ctx, http.MethodGet, path, nil, &list); fallbackErr != nil {
					failed++
					continue
				}
				appendAssignments(row, list.Value)
			}
			continue
		}
		seenResponses := map[int]bool{}
		for _, item := range resp.Responses {
			idx, err := strconv.Atoi(item.ID)
			if err != nil || idx < 1 || start+idx-1 >= len(spRows) {
				failed++
				continue
			}
			seenResponses[idx] = true
			row := spRows[start+idx-1]
			if item.Status/100 == 2 {
				appendAssignments(row, item.Body.Value)
				continue
			}
			if item.Status != http.StatusBadRequest {
				failed++
				continue
			}
			var list assignmentList
			path := "/servicePrincipals/" + url.PathEscape(row.ID) + "/appRoleAssignments?$select=id,appRoleId,principalId,principalType,resourceId"
			if fallbackErr := graph.request(ctx, http.MethodGet, path, nil, &list); fallbackErr != nil {
				failed++
				continue
			}
			appendAssignments(row, list.Value)
		}
		for idx := 1; idx <= end-start; idx++ {
			if seenResponses[idx] {
				continue
			}
			failed++
		}
	}
	roleNames := map[string]map[string]string{}
	rids := make([]string, 0, len(resourceIDs))
	for id := range resourceIDs {
		rids = append(rids, id)
	}
	if len(rids) > 50 {
		rids = rids[:50]
	}
	for start := 0; start < len(rids); start += 20 {
		end := start + 20
		if end > len(rids) {
			end = len(rids)
		}
		requests := make([]map[string]any, 0, end-start)
		for i, id := range rids[start:end] {
			requests = append(requests, map[string]any{
				"id":     strconv.Itoa(i + 1),
				"method": "GET",
				"url":    "/servicePrincipals/" + url.PathEscape(id) + "?$select=id,appRoles",
			})
		}
		var resp struct {
			Responses []struct {
				ID     string `json:"id"`
				Status int    `json:"status"`
				Body   struct {
					AppRoles []struct {
						ID          string `json:"id"`
						DisplayName string `json:"displayName"`
						Value       string `json:"value"`
					} `json:"appRoles"`
				} `json:"body"`
			} `json:"responses"`
		}
		if err := graph.request(ctx, http.MethodPost, "/$batch", map[string]any{"requests": requests}, &resp); err != nil {
			continue
		}
		for _, item := range resp.Responses {
			idx, err := strconv.Atoi(item.ID)
			if err != nil || idx < 1 || start+idx-1 >= len(rids) || item.Status/100 != 2 {
				continue
			}
			names := map[string]string{}
			for _, role := range item.Body.AppRoles {
				names[role.ID] = firstNonEmpty(role.DisplayName, role.Value)
			}
			roleNames[rids[start+idx-1]] = names
		}
	}
	appGrantCount := 0
	for i := range snap.AppGrants {
		if snap.AppGrants[i].GrantKind != "application" {
			continue
		}
		appGrantCount++
		if names := roleNames[snap.AppGrants[i].ResourceID]; names != nil {
			if resolved := names[snap.AppGrants[i].AppRoleID]; resolved != "" {
				snap.AppGrants[i].Permission = resolved
			}
		}
	}
	result.Detail["application_grants"] = appGrantCount
	result.Detail["delegated_grants"] = len(snap.AppGrants) - appGrantCount
	if failed > 0 {
		result.Detail["failed_requests"] = failed
	}
	if len(snap.AppGrants) == 0 {
		if failed > 0 {
			result.State = "error"
			result.LastError = "application role assignment lookup failed for all service principals"
		} else {
			result.State = "empty"
		}
	}
	return result
}

func collectFederation(ctx context.Context, graph *graphClient, snap *EntraSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "entra_federation", State: "ready", Detail: map[string]any{}}
	var domains struct {
		Value []struct {
			ID                 string `json:"id"`
			IsVerified         bool   `json:"isVerified"`
			IsDefault          bool   `json:"isDefault"`
			AuthenticationType string `json:"authenticationType"`
			AvailabilityStatus string `json:"availabilityStatus"`
		} `json:"value"`
	}
	if err := graph.collectionDecode(ctx, "/domains?$select=id,isVerified,isDefault,authenticationType,availabilityStatus", &domains); err != nil {
		result.State, result.LastError = "error", err.Error()
		return result
	}
	federated := 0
	for _, domain := range domains.Value {
		if domain.ID == "" {
			continue
		}
		if strings.EqualFold(domain.AuthenticationType, "Federated") {
			federated++
		}
		snap.FederationConfigs = append(snap.FederationConfigs, EntraFederationConfig{
			ConfigKind:  "domain_auth",
			Identifier:  strings.ToLower(domain.ID),
			DisplayName: strings.ToLower(domain.ID),
			Enabled:     domain.IsVerified,
			Details: map[string]any{
				"is_verified":         domain.IsVerified,
				"is_default":          domain.IsDefault,
				"authentication_type": domain.AuthenticationType,
				"availability_status": domain.AvailabilityStatus,
				"federated":           strings.EqualFold(domain.AuthenticationType, "Federated"),
			},
		})
	}
	var org struct {
		OnPremisesSyncEnabled      *bool  `json:"onPremisesSyncEnabled"`
		OnPremisesLastSyncDateTime string `json:"onPremisesLastSyncDateTime"`
	}
	if err := graph.request(ctx, http.MethodGet, "/organization?$select=id,onPremisesSyncEnabled,onPremisesLastSyncDateTime", nil, &org); err == nil {
		enabled := org.OnPremisesSyncEnabled != nil && *org.OnPremisesSyncEnabled
		snap.FederationConfigs = append(snap.FederationConfigs, EntraFederationConfig{
			ConfigKind:  "hybrid_sync",
			Identifier:  snap.TenantID,
			DisplayName: "AD to Entra sync",
			Enabled:     enabled,
			Details: map[string]any{
				"enabled":      enabled,
				"last_sync_at": org.OnPremisesLastSyncDateTime,
			},
		})
	}
	result.Detail["domain_configs"] = len(domains.Value)
	result.Detail["federated_domains"] = federated
	result.Detail["configs"] = len(snap.FederationConfigs)
	if len(snap.FederationConfigs) == 0 {
		result.State = "empty"
	}
	return result
}

func collectExternalTenants(ctx context.Context, graph *graphClient, snap *EntraSnapshot) CapabilityResult {
	result := CapabilityResult{Key: "entra_external_tenants", State: "ready", Detail: map[string]any{}}
	domains := []string{}
	for _, identity := range snap.Identities {
		if identity.Origin != "guest" && identity.ExternalAccess == "" {
			continue
		}
		domain := ""
		if idx := strings.LastIndex(identity.UPN, "@"); idx >= 0 {
			domain = strings.ToLower(strings.TrimSpace(identity.UPN[idx+1:]))
		}
		if domain == "" || !validDomainName(domain) {
			continue
		}
		skip := false
		for _, verified := range snap.VerifiedDomains {
			if strings.EqualFold(verified, domain) {
				skip = true
				break
			}
		}
		if !skip {
			domains = appendUnique(domains, domain)
		}
	}
	if len(domains) > 20 {
		result.Detail["truncated"] = true
		domains = domains[:20]
	}
	failed := 0
	for _, domain := range domains {
		var info struct {
			TenantID      string `json:"tenantId"`
			DisplayName   string `json:"displayName"`
			DefaultDomain string `json:"defaultDomainName"`
		}
		path := "/tenantRelationships/findTenantInformationByDomainName(domainName='" + domain + "')"
		if err := graph.request(ctx, http.MethodGet, path, nil, &info); err != nil || strings.TrimSpace(info.TenantID) == "" {
			failed++
			continue
		}
		snap.ExternalTenants = append(snap.ExternalTenants, EntraExternalTenant{
			TenantID:      info.TenantID,
			DisplayName:   info.DisplayName,
			DefaultDomain: firstNonEmpty(info.DefaultDomain, domain),
			Extra:         map[string]any{"domain": domain},
		})
	}
	result.Detail["external_tenants"] = len(snap.ExternalTenants)
	result.Detail["guest_domains_checked"] = len(domains)
	if failed > 0 {
		result.Detail["failed_lookups"] = failed
	}
	if len(snap.ExternalTenants) == 0 {
		if failed > 0 {
			result.State = "error"
			result.LastError = "cross-tenant information lookup failed; Directory.Read.All or TenantRelationship.Read.All may be required"
		} else {
			result.State = "empty"
		}
	}
	return result
}

func validDomainName(domain string) bool {
	if len(domain) < 3 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	for _, r := range domain {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func (g *graphClient) collectionDecode(ctx context.Context, pathOrURL string, out any) error {
	col, err := g.collection(ctx, pathOrURL)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{"value": col.Items})
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

type armClient struct {
	http  *http.Client
	base  string
	token string
}

func (a *armClient) get(ctx context.Context, path string, out any) error {
	endpoint := strings.TrimRight(a.base, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		msg := resp.Status
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			msg = e.Error.Code + ": " + truncatePlain(e.Error.Message, 500)
		}
		return fmt.Errorf("arm %d: %s", resp.StatusCode, msg)
	}
	if out != nil && len(body) > 0 {
		return json.Unmarshal(body, out)
	}
	return nil
}

func fetchAppOwners(ctx context.Context, graph *graphClient, apps map[string]graphApp) (map[string][]string, error) {
	// The parameter type above mirrors appRow in CollectEntra. Kept as a
	// separate helper so owner lookup failures never fail the snapshot.
	out := map[string][]string{}
	ids := make([]string, 0, len(apps))
	for _, app := range apps {
		if app.ID != "" {
			ids = append(ids, app.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	for start := 0; start < len(ids); start += 20 {
		end := start + 20
		if end > len(ids) {
			end = len(ids)
		}
		requests := make([]map[string]any, 0, end-start)
		for i, id := range ids[start:end] {
			requests = append(requests, map[string]any{
				"id":     strconv.Itoa(i + 1),
				"method": "GET",
				"url":    "/applications/" + id + "/owners?$select=id,displayName",
			})
		}
		var resp struct {
			Responses []struct {
				ID     string `json:"id"`
				Status int    `json:"status"`
				Body   struct {
					Value []struct {
						DisplayName string `json:"displayName"`
					} `json:"value"`
				} `json:"body"`
			} `json:"responses"`
		}
		if err := graph.request(ctx, http.MethodPost, "/$batch", map[string]any{"requests": requests}, &resp); err != nil {
			return out, err
		}
		for _, item := range resp.Responses {
			idx, err := strconv.Atoi(item.ID)
			if err != nil || idx < 1 || start+idx-1 >= len(ids) || item.Status/100 != 2 {
				continue
			}
			names := make([]string, 0, len(item.Body.Value))
			for _, owner := range item.Body.Value {
				if owner.DisplayName != "" {
					names = append(names, owner.DisplayName)
				}
			}
			out[ids[start+idx-1]] = names
		}
	}
	return out, nil
}

func graphItemID(raw json.RawMessage) string {
	var item struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return ""
	}
	return item.ID
}

func stringCursor(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func mergeUnique(existing []string, values ...string) []string {
	out := append([]string(nil), existing...)
	for _, value := range values {
		out = appendUnique(out, value)
	}
	return out
}

func appendUniqueStringAny(existing any, value string) []string {
	var out []string
	if list, ok := existing.([]string); ok {
		out = append(out, list...)
	}
	return appendUnique(out, value)
}

func truncatePlain(v string, max int) string {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) > max {
		return v[:max]
	}
	return v
}

func abs(values []string) []string {
	return append([]string(nil), values...)
}

func guestAccess(userType string) string {
	if strings.EqualFold(userType, "Guest") {
		return "b2b_guest"
	}
	return ""
}

func appSubtype(hasRegistration bool, spType string) string {
	if strings.EqualFold(spType, "ManagedIdentity") {
		return "managed_identity"
	}
	if hasRegistration {
		return "app_registration"
	}
	return "enterprise_app"
}

func mapDeviceJoinType(trustType string) string {
	switch strings.ToLower(strings.TrimSpace(trustType)) {
	case "serverad":
		return "entra_hybrid"
	case "azuread":
		return "entra_joined"
	case "workplace":
		return "entra_registered"
	default:
		return "unknown"
	}
}

func alternativeNameSID(names []string) string {
	for _, name := range names {
		upper := strings.ToUpper(strings.TrimSpace(name))
		if strings.HasPrefix(upper, "SID:") {
			return strings.TrimSpace(name[4:])
		}
		if strings.HasPrefix(upper, "SID=") {
			return strings.TrimSpace(name[4:])
		}
	}
	return ""
}

func credentialState(passwords []graphCredential, keys []graphCredential) (string, *time.Time) {
	if len(passwords) == 0 && len(keys) == 0 {
		return "none", nil
	}
	now := time.Now()
	expired := 0
	expiring := 0
	var latest *time.Time
	check := func(raw string) {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return
		}
		if latest == nil || parsed.After(*latest) {
			copy := parsed
			latest = &copy
		}
		if parsed.Before(now) {
			expired++
		} else if parsed.Before(now.Add(30 * 24 * time.Hour)) {
			expiring++
		}
	}
	for _, credential := range passwords {
		check(credential.EndDateTime)
	}
	for _, credential := range keys {
		check(credential.EndDateTime)
	}
	total := len(passwords) + len(keys)
	switch {
	case expired == total:
		return "expired", latest
	case expiring > 0:
		return "expiring_soon", latest
	case latest != nil:
		return "valid", latest
	default:
		return "configured", nil
	}
}
