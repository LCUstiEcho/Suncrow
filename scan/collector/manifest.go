// Package collector implements the declarative collection-plugin contract.
// A plugin is data, not code: a signed manifest declares one HTTP JSON action,
// its egress allowlist, rate/size limits and how response fields map into
// Suncrow assets. The control plane validates the manifest before every run.
package collector

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Schema = "suncrow.collector/v1"

var (
	ErrInvalidManifest  = errors.New("invalid collection plugin manifest")
	ErrInvalidSignature = errors.New("invalid collection plugin signature")
)

type Manifest struct {
	Schema      string   `json:"schema"`
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	License     string   `json:"license,omitempty"`
	SourceURL   string   `json:"source_url,omitempty"`
	Egress      Egress   `json:"egress"`
	Inputs      []string `json:"inputs,omitempty"`
	Outputs     []string `json:"outputs,omitempty"`
	Action      Action   `json:"action"`
	Limits      Limits   `json:"limits"`
}

type Egress struct {
	AllowHosts           []string `json:"allow_hosts"`
	AllowHTTP            bool     `json:"allow_http,omitempty"`
	MaxRequestsPerMinute int      `json:"max_requests_per_minute,omitempty"`
	TimeoutSeconds       int      `json:"timeout_seconds,omitempty"`
}

type Action struct {
	Type              string             `json:"type"`
	Method            string             `json:"method,omitempty"`
	URLTemplate       string             `json:"url_template"`
	Headers           map[string]string  `json:"headers,omitempty"`
	CredentialHeaders []CredentialHeader `json:"credential_headers,omitempty"`
	ResultsPath       string             `json:"results_path,omitempty"`
	FieldMap          map[string]string  `json:"field_map"`
}

type CredentialHeader struct {
	Header string `json:"header"`
	Secret string `json:"secret"`
	Prefix string `json:"prefix,omitempty"`
}

type Limits struct {
	MaxTargetsPerRun int `json:"max_targets_per_run,omitempty"`
	MaxResponseBytes int `json:"max_response_bytes,omitempty"`
}

var (
	slugPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	headerNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	secretNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

func (m *Manifest) Normalize() {
	m.Schema = strings.TrimSpace(m.Schema)
	m.Slug = strings.ToLower(strings.TrimSpace(m.Slug))
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.License = strings.TrimSpace(m.License)
	m.SourceURL = strings.TrimSpace(m.SourceURL)
	m.Action.Type = strings.ToLower(strings.TrimSpace(m.Action.Type))
	m.Action.Method = strings.ToUpper(strings.TrimSpace(m.Action.Method))
	if m.Action.Method == "" {
		m.Action.Method = http.MethodGet
	}
	m.Action.URLTemplate = strings.TrimSpace(m.Action.URLTemplate)
	m.Action.ResultsPath = strings.TrimSpace(m.Action.ResultsPath)
	for i := range m.Action.CredentialHeaders {
		m.Action.CredentialHeaders[i].Header = http.CanonicalHeaderKey(strings.TrimSpace(m.Action.CredentialHeaders[i].Header))
		m.Action.CredentialHeaders[i].Secret = strings.ToLower(strings.TrimSpace(m.Action.CredentialHeaders[i].Secret))
	}
	if m.Egress.MaxRequestsPerMinute == 0 {
		m.Egress.MaxRequestsPerMinute = 60
	}
	if m.Egress.TimeoutSeconds == 0 {
		m.Egress.TimeoutSeconds = 20
	}
	if m.Limits.MaxTargetsPerRun == 0 {
		m.Limits.MaxTargetsPerRun = 50
	}
	if m.Limits.MaxResponseBytes == 0 {
		m.Limits.MaxResponseBytes = 2 << 20
	}
	for i := range m.Egress.AllowHosts {
		m.Egress.AllowHosts[i] = strings.ToLower(strings.TrimSpace(m.Egress.AllowHosts[i]))
	}
}

func (m Manifest) Validate() error {
	m.Normalize()
	if m.Schema != Schema {
		return fmt.Errorf("%w: schema must be %s", ErrInvalidManifest, Schema)
	}
	if !slugPattern.MatchString(m.Slug) {
		return fmt.Errorf("%w: slug must match %s", ErrInvalidManifest, slugPattern.String())
	}
	if m.Name == "" || len(m.Name) > 120 {
		return fmt.Errorf("%w: name is required and must be at most 120 bytes", ErrInvalidManifest)
	}
	if m.Version == "" || len(m.Version) > 64 {
		return fmt.Errorf("%w: version is required and must be at most 64 bytes", ErrInvalidManifest)
	}
	if m.Action.Type != "http_json" {
		return fmt.Errorf("%w: action.type must be http_json", ErrInvalidManifest)
	}
	if m.Action.Method != http.MethodGet && m.Action.Method != http.MethodPost {
		return fmt.Errorf("%w: action.method must be GET or POST", ErrInvalidManifest)
	}
	if strings.TrimSpace(m.Action.URLTemplate) == "" {
		return fmt.Errorf("%w: action.url_template is required", ErrInvalidManifest)
	}
	if !strings.Contains(m.Action.URLTemplate, "{target}") &&
		!strings.Contains(m.Action.URLTemplate, "{domain}") &&
		!strings.Contains(m.Action.URLTemplate, "{ip}") {
		return fmt.Errorf("%w: action.url_template must contain {target}, {domain} or {ip}", ErrInvalidManifest)
	}
	if len(m.Egress.AllowHosts) == 0 {
		return fmt.Errorf("%w: egress.allow_hosts is required", ErrInvalidManifest)
	}
	for _, host := range m.Egress.AllowHosts {
		if err := validateAllowHost(host); err != nil {
			return fmt.Errorf("%w: egress.allow_hosts: %v", ErrInvalidManifest, err)
		}
	}
	if m.Egress.MaxRequestsPerMinute < 1 || m.Egress.MaxRequestsPerMinute > 600 {
		return fmt.Errorf("%w: egress.max_requests_per_minute must be 1..600", ErrInvalidManifest)
	}
	if m.Egress.TimeoutSeconds < 1 || m.Egress.TimeoutSeconds > 120 {
		return fmt.Errorf("%w: egress.timeout_seconds must be 1..120", ErrInvalidManifest)
	}
	if m.Limits.MaxTargetsPerRun < 1 || m.Limits.MaxTargetsPerRun > 500 {
		return fmt.Errorf("%w: limits.max_targets_per_run must be 1..500", ErrInvalidManifest)
	}
	if m.Limits.MaxResponseBytes < 1024 || m.Limits.MaxResponseBytes > 8<<20 {
		return fmt.Errorf("%w: limits.max_response_bytes must be 1024..8388608", ErrInvalidManifest)
	}
	for name := range m.Action.Headers {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "authorization", "cookie", "x-api-key", "proxy-authorization":
			return fmt.Errorf("%w: secret headers must come from a credential, not the public manifest", ErrInvalidManifest)
		}
	}
	if len(m.Action.CredentialHeaders) > 8 {
		return fmt.Errorf("%w: action.credential_headers supports at most 8 entries", ErrInvalidManifest)
	}
	seenHeaders := map[string]bool{}
	for _, credential := range m.Action.CredentialHeaders {
		if !headerNamePattern.MatchString(credential.Header) {
			return fmt.Errorf("%w: credential header %q is invalid", ErrInvalidManifest, credential.Header)
		}
		switch strings.ToLower(credential.Header) {
		case "host", "content-length", "connection", "transfer-encoding":
			return fmt.Errorf("%w: credential header %q is managed by the HTTP client", ErrInvalidManifest, credential.Header)
		}
		if seenHeaders[strings.ToLower(credential.Header)] {
			return fmt.Errorf("%w: credential header %q is duplicated", ErrInvalidManifest, credential.Header)
		}
		seenHeaders[strings.ToLower(credential.Header)] = true
		if !secretNamePattern.MatchString(credential.Secret) {
			return fmt.Errorf("%w: credential secret name %q must match %s", ErrInvalidManifest, credential.Secret, secretNamePattern.String())
		}
		if len(credential.Prefix) > 128 || strings.ContainsRune(credential.Prefix, 0) || strings.ContainsAny(credential.Prefix, "\r\n") {
			return fmt.Errorf("%w: credential header %q has an invalid prefix", ErrInvalidManifest, credential.Header)
		}
	}
	if len(m.Action.FieldMap) == 0 {
		return fmt.Errorf("%w: action.field_map is required", ErrInvalidManifest)
	}
	allowedFields := map[string]bool{
		"type": true, "domain": true, "ip": true, "url": true,
		"app_name": true, "bundle_id": true, "category": true, "description": true,
		"developer": true, "icon_url": true, "store_url": true, "version": true,
		"platform": true, "icp": true,
	}
	recognized := false
	for output := range m.Action.FieldMap {
		if !allowedFields[output] {
			return fmt.Errorf("%w: unsupported field_map output %q", ErrInvalidManifest, output)
		}
		if output == "domain" || output == "ip" || output == "url" || output == "app_name" || output == "bundle_id" {
			recognized = true
		}
	}
	if !recognized {
		return fmt.Errorf("%w: field_map must map at least one asset identity field", ErrInvalidManifest)
	}
	return nil
}

func validateAllowHost(host string) error {
	host = strings.TrimPrefix(strings.TrimSpace(host), "*.")
	if host == "" || strings.ContainsAny(host, "/:@") {
		return fmt.Errorf("invalid host %q", host)
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("host %q must be a domain or IP", host)
	}
	return nil
}

// CanonicalJSON returns the deterministic bytes covered by a signature.
func (m Manifest) CanonicalJSON() ([]byte, error) {
	m.Normalize()
	return json.Marshal(m)
}

// SHA256 returns the canonical manifest digest.
func (m Manifest) SHA256() (string, error) {
	raw, err := m.CanonicalJSON()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Verify checks an Ed25519 signature over the canonical manifest.
func Verify(m Manifest, signatureB64, publicKeyB64 string) error {
	raw, err := m.CanonicalJSON()
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signatureB64))
	if err != nil {
		return fmt.Errorf("%w: signature is not valid base64", ErrInvalidSignature)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKeyB64))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key is not a valid Ed25519 key", ErrInvalidSignature)
	}
	if !ed25519.Verify(ed25519.PublicKey(key), raw, sig) {
		return ErrInvalidSignature
	}
	return nil
}

// Row is one normalized collector result.
type Row map[string]string

// Fetch runs the declared HTTP action for one target.
func (m Manifest) Fetch(ctx context.Context, target string, client *http.Client) ([]Row, error) {
	return m.FetchWithSecrets(ctx, target, client, nil)
}

// FetchWithSecrets runs the declared HTTP action and injects credential headers
// from values supplied by the control plane. Manifest files contain only the
// logical secret names, never the secret values.
func (m Manifest) FetchWithSecrets(ctx context.Context, target string, client *http.Client, secrets map[string]string) ([]Row, error) {
	m.Normalize()
	if err := m.Validate(); err != nil {
		return nil, err
	}
	endpoint, err := m.buildURL(target)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{}
	}
	clientCopy := *client
	previousRedirect := clientCopy.CheckRedirect
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("collector stopped after 5 redirects")
		}
		if err := m.validateEndpointURL(req.URL); err != nil {
			return err
		}
		if previousRedirect != nil {
			return previousRedirect(req, via)
		}
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(m.Egress.TimeoutSeconds)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, m.Action.Method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Suncrow collector "+m.Slug+"/"+m.Version)
	for name, value := range m.Action.Headers {
		req.Header.Set(name, value)
	}
	for _, credential := range m.Action.CredentialHeaders {
		value, ok := secrets[credential.Secret]
		if !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("collector credential %q is not configured", credential.Secret)
		}
		value = credential.Prefix + value
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("collector credential %q contains invalid header characters", credential.Secret)
		}
		req.Header.Set(credential.Header, value)
	}
	resp, err := clientCopy.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(m.Limits.MaxResponseBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > m.Limits.MaxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", m.Limits.MaxResponseBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("collector endpoint returned %d", resp.StatusCode)
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("decode collector response: %w", err)
	}
	items, err := extractItems(decoded, m.Action.ResultsPath)
	if err != nil {
		return nil, err
	}
	rows := make([]Row, 0, len(items))
	for _, item := range items {
		if len(rows) >= 2000 {
			break
		}
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		row := Row{}
		for output, source := range m.Action.FieldMap {
			if value := lookupValue(obj, source); value != "" {
				row[output] = value
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (m Manifest) buildURL(target string) (string, error) {
	host := target
	if strings.Contains(target, "://") {
		if u, err := url.Parse(target); err == nil {
			host = u.Hostname()
		}
	}
	ip := ""
	if net.ParseIP(host) != nil {
		ip = host
	}
	replacer := strings.NewReplacer(
		"{target}", url.QueryEscape(target),
		"{domain}", url.QueryEscape(host),
		"{ip}", url.QueryEscape(ip),
	)
	raw := replacer.Replace(m.Action.URLTemplate)
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if err := m.validateEndpointURL(u); err != nil {
		return "", err
	}
	return u.String(), nil
}

func (m Manifest) validateEndpointURL(u *url.URL) error {
	if u == nil || u.Hostname() == "" {
		return fmt.Errorf("collector URL must include a host")
	}
	if u.User != nil {
		return fmt.Errorf("collector URL must not include credentials")
	}
	if u.Scheme != "https" && !(m.Egress.AllowHTTP && u.Scheme == "http") {
		return fmt.Errorf("collector URL must use https")
	}
	if !m.hostAllowed(u.Hostname()) {
		return fmt.Errorf("collector host %q is outside egress.allow_hosts", u.Hostname())
	}
	return nil
}

func (m Manifest) hostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, allowed := range m.Egress.AllowHosts {
		base := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(allowed)), "*.")
		if host == base || strings.HasSuffix(host, "."+base) {
			return true
		}
	}
	return false
}

func extractItems(decoded any, path string) ([]any, error) {
	value := decoded
	if path != "" {
		for _, part := range strings.Split(path, ".") {
			obj, ok := value.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("results_path %q does not resolve", path)
			}
			value = obj[part]
		}
	} else if obj, ok := value.(map[string]any); ok {
		for _, key := range []string{"results", "apps", "data", "items"} {
			if _, exists := obj[key]; exists {
				value = obj[key]
				break
			}
		}
	}
	list, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("collector response does not contain a result array")
	}
	return list, nil
}

func lookupValue(obj map[string]any, path string) string {
	var value any = obj
	for _, part := range strings.Split(path, ".") {
		next, ok := value.(map[string]any)
		if !ok {
			return ""
		}
		value = next[part]
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}
