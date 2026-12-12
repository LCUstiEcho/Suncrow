// Package fofa is a small server-side client for the FOFA asset index.
//
// FOFA is a third-party index, not a scanner. Queries are made by the control
// plane, results are previewed before import, and the API key never reaches the
// browser, the model context, or a scan container.
package fofa

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/assetsource"
)

const (
	// DefaultBaseURL is the public FOFA API origin.
	DefaultBaseURL   = "https://fofa.info"
	maxResponseBytes = 16 << 20
)

// DefaultFields is the enrichment-oriented field set requested by the UI.
// Icon/JARM/CNAME/geography fields are included; when an account's plan
// rejects one, Search automatically drops just that field and reports it in
// DroppedFields instead of failing the whole query.
var DefaultFields = []string{
	"host", "ip", "port", "protocol", "domain", "title", "server", "icp", "link",
	"icon_hash", "jarm", "cname", "country", "province", "city", "os", "header",
}

// AllowedFields is the server-side whitelist. Unknown fields are rejected so a
// caller cannot smuggle arbitrary API parameters through the fields list.
var AllowedFields = map[string]bool{
	"host": true, "ip": true, "port": true, "protocol": true,
	"domain": true, "title": true, "server": true, "icp": true,
	"lastupdatetime": true, "link": true, "icon_hash": true,
	"jarm": true, "cname": true, "country": true, "province": true,
	"city": true, "os": true, "header": true, "banner": true,
	"cert": true, "product": true, "product_category": true, "fid": true,
}

var sortedAllowedFields = func() []string {
	out := make([]string, 0, len(AllowedFields))
	for name := range AllowedFields {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}()

// AllowedFieldNames returns the whitelist in stable order for API docs/tests.
func AllowedFieldNames() []string {
	return append([]string(nil), sortedAllowedFields...)
}

// ErrInvalidQuery marks a query/field/page validation failure.
var ErrInvalidQuery = errors.New("invalid FOFA query")

// Client calls one FOFA account. HTTPClient may be nil.
type Client struct {
	BaseURL     string
	Email       string
	APIKey      string
	HTTPClient  *http.Client
	Runtime     *assetsource.Runtime
	MinInterval time.Duration
	NoCache     bool
}

// Item is one normalized FOFA row plus its truncated raw record.
type Item struct {
	ExternalID string            `json:"external_id"`
	Host       string            `json:"host"`
	Domain     string            `json:"domain"`
	IP         string            `json:"ip"`
	Port       int               `json:"port,omitempty"`
	Protocol   string            `json:"protocol"`
	Title      string            `json:"title"`
	Server     string            `json:"server"`
	ICP        string            `json:"icp,omitempty"`
	Link       string            `json:"link,omitempty"`
	IconHash   string            `json:"icon_hash,omitempty"`
	JARM       string            `json:"jarm,omitempty"`
	CNAME      string            `json:"cname,omitempty"`
	Country    string            `json:"country,omitempty"`
	Province   string            `json:"province,omitempty"`
	City       string            `json:"city,omitempty"`
	OS         string            `json:"os,omitempty"`
	ObservedAt *time.Time        `json:"observed_at,omitempty"`
	Raw        map[string]string `json:"raw"`
}

// Result is one search page.
type Result struct {
	Total          int             `json:"total"`
	Page           int             `json:"page"`
	Size           int             `json:"size"`
	Items          []Item          `json:"items"`
	Fields         []string        `json:"fields"`
	DroppedFields  []string        `json:"dropped_fields,omitempty"`
	ConsumedFPoint float64         `json:"consumed_fpoint"`
	Raw            json.RawMessage `json:"-"`
}

// Info is the account information returned by /api/v1/info/my.
type Info struct {
	Email           string  `json:"email"`
	Username        string  `json:"username"`
	Category        string  `json:"category"`
	FCoin           float64 `json:"fcoin"`
	FPoint          float64 `json:"fofa_point"`
	RemainFreePoint float64 `json:"remain_free_point"`
	RemainAPIQuery  int     `json:"remain_api_query"`
	RemainAPIData   int     `json:"remain_api_data"`
	VIPLevel        int     `json:"vip_level"`
	IsVIP           bool    `json:"isvip"`
	IsVerified      bool    `json:"is_verified"`
	Expiration      string  `json:"expiration"`
	Message         string  `json:"message"`
}

// RetryBaseDelay is the first backoff for FOFA rate-limit responses. Tests
// lower it; production uses a value comfortably above one request per second.
var RetryBaseDelay = 1200 * time.Millisecond

const maxRateLimitRetries = 4

var permissionFieldPatterns = []*regexp.Regexp{
	regexp.MustCompile(`没有权限搜索\s*([a-zA-Z0-9_]+)\s*字段`),
	regexp.MustCompile(`(?i)no permission[^a-zA-Z0-9_]*([a-zA-Z0-9_]+)`),
	regexp.MustCompile(`(?i)field\s+["']?([a-zA-Z0-9_]+)["']?\s+(?:is\s+)?not\s+allowed`),
}

func (c *Client) baseURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	return base
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// NormalizeFields lowercases, de-duplicates, and validates a field list.
func NormalizeFields(fields []string) ([]string, error) {
	if len(fields) == 0 {
		return append([]string(nil), DefaultFields...), nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, raw := range fields {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || seen[name] {
			continue
		}
		if !AllowedFields[name] {
			return nil, fmt.Errorf("%w: unsupported field %q", ErrInvalidQuery, name)
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return append([]string(nil), DefaultFields...), nil
	}
	return out, nil
}

// Search runs one FOFA search. page starts at 1; size is 1..200.
func (c *Client) Search(ctx context.Context, query string, fields []string, page, size int, full bool) (*Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is required", ErrInvalidQuery)
	}
	if len(query) > 2048 {
		return nil, fmt.Errorf("%w: query exceeds 2048 bytes", ErrInvalidQuery)
	}
	if page < 1 || page > 100 {
		return nil, fmt.Errorf("%w: page must be between 1 and 100", ErrInvalidQuery)
	}
	if size < 1 || size > 200 {
		return nil, fmt.Errorf("%w: size must be between 1 and 200", ErrInvalidQuery)
	}
	fields, err := NormalizeFields(fields)
	if err != nil {
		return nil, err
	}
	email := strings.TrimSpace(c.Email)
	key := strings.TrimSpace(c.APIKey)
	if key == "" {
		return nil, fmt.Errorf("%w: FOFA API key is required", ErrInvalidQuery)
	}
	var dropped []string
	rateRetries := 0
	for {
		parsed, raw, err := c.searchOnce(ctx, email, key, query, fields, page, size, full)
		if err != nil {
			if field, ok := permissionDeniedField(err); ok && len(fields) > 1 {
				next := removeField(fields, field)
				if len(next) == len(fields) {
					return nil, err
				}
				fields = next
				dropped = append(dropped, field)
				continue
			}
			if isRateLimited(err) && rateRetries < maxRateLimitRetries {
				if sleepErr := sleepContext(ctx, RetryBaseDelay<<rateRetries); sleepErr != nil {
					return nil, sleepErr
				}
				rateRetries++
				continue
			}
			return nil, err
		}
		parsed.Page = page
		parsed.Size = size
		parsed.Raw = raw
		parsed.Fields = append([]string(nil), fields...)
		parsed.DroppedFields = append([]string(nil), dropped...)
		return parsed, nil
	}
}

func (c *Client) searchOnce(ctx context.Context, email, key, query string, fields []string, page, size int, full bool) (*Result, []byte, error) {
	q := url.Values{}
	if email != "" {
		q.Set("email", email)
	}
	q.Set("key", key)
	q.Set("qbase64", base64.StdEncoding.EncodeToString([]byte(query)))
	q.Set("fields", strings.Join(fields, ","))
	q.Set("page", strconv.Itoa(page))
	q.Set("size", strconv.Itoa(size))
	if full {
		q.Set("full", "true")
	}
	endpoint := c.baseURL() + "/api/v1/search/all?" + q.Encode()
	cacheKey := assetsource.Hash("fofa", "search", c.baseURL(), email, key, query,
		strings.Join(fields, ","), strconv.Itoa(page), strconv.Itoa(size), strconv.FormatBool(full))
	raw, err := c.get(ctx, endpoint, cacheKey, 2*time.Minute, 10*time.Minute)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := parseSearch(raw, fields)
	if err != nil {
		c.runtime().RecordError("fofa", err)
		return nil, nil, err
	}
	return parsed, raw, nil
}

// Info verifies credentials without consuming search points.
func (c *Client) Info(ctx context.Context) (*Info, error) {
	email := strings.TrimSpace(c.Email)
	key := strings.TrimSpace(c.APIKey)
	if key == "" {
		return nil, fmt.Errorf("%w: FOFA API key is required", ErrInvalidQuery)
	}
	q := url.Values{"key": {key}}
	if email != "" {
		q.Set("email", email)
	}
	cacheKey := assetsource.Hash("fofa", "info", c.baseURL(), email, key)
	raw, err := c.get(ctx, c.baseURL()+"/api/v1/info/my?"+q.Encode(), cacheKey, 5*time.Minute, 15*time.Minute)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Error  json.RawMessage `json:"error"`
		ErrMsg string          `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		err = fmt.Errorf("parse FOFA info response: %w", err)
		c.runtime().RecordError("fofa", err)
		return nil, err
	}
	if truthy(envelope.Error) {
		err = fmt.Errorf("FOFA API error: %s", firstNonEmpty(envelope.ErrMsg, "unknown error"))
		c.runtime().RecordError("fofa", err)
		return nil, err
	}
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		err = fmt.Errorf("parse FOFA info response: %w", err)
		c.runtime().RecordError("fofa", err)
		return nil, err
	}
	return &info, nil
}

func (c *Client) runtime() *assetsource.Runtime {
	if c.Runtime != nil {
		return c.Runtime
	}
	return assetsource.Default
}

func (c *Client) rateKey() string {
	return assetsource.Hash("fofa", strings.TrimSpace(c.Email), strings.TrimSpace(c.APIKey))
}

func (c *Client) get(ctx context.Context, endpoint, cacheKey string, ttl, staleTTL time.Duration) ([]byte, error) {
	if c.NoCache {
		ttl = 0
		staleTTL = 0
	}
	resp, err := assetsource.Fetch(ctx, c.Runtime, assetsource.Options{
		Source:      "fofa",
		RateKey:     c.rateKey(),
		CacheKey:    cacheKey,
		TTL:         ttl,
		StaleTTL:    staleTTL,
		MinInterval: c.MinInterval,
		MaxBytes:    maxResponseBytes,
		Cacheable:   cacheableFOFAResponse,
	}, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Suncrow/1.0")
		return c.httpClient().Do(req)
	})
	if err != nil {
		return nil, fmt.Errorf("call FOFA API: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(resp.Body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, fmt.Errorf("FOFA API returned HTTP %d: %s", resp.StatusCode, snippet)
	}
	return resp.Body, nil
}

func cacheableFOFAResponse(status int, body []byte) bool {
	if status < 200 || status >= 300 {
		return false
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && truthy(envelope.Error) {
		return false
	}
	return true
}

func parseSearch(raw []byte, fields []string) (*Result, error) {
	var envelope struct {
		Error          json.RawMessage `json:"error"`
		ErrMsg         string          `json:"errmsg"`
		Total          int             `json:"total"`
		Page           int             `json:"page"`
		Size           int             `json:"size"`
		Results        json.RawMessage `json:"results"`
		ConsumedFPoint float64         `json:"consumed_fpoint"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("parse FOFA response: %w", err)
	}
	if truthy(envelope.Error) {
		return nil, fmt.Errorf("FOFA API error: %s", firstNonEmpty(envelope.ErrMsg, "unknown error"))
	}
	items, err := parseResults(envelope.Results, fields)
	if err != nil {
		return nil, err
	}
	total := envelope.Total
	// FOFA v1 reports the hit count as "size" and has no "total" field.
	if total <= 0 && envelope.Size > 0 {
		total = envelope.Size
	}
	return &Result{
		Total:          total,
		ConsumedFPoint: envelope.ConsumedFPoint,
		Items:          items,
	}, nil
}

func parseResults(raw json.RawMessage, fields []string) ([]Item, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []Item{}, nil
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err == nil {
		out := make([]Item, 0, len(rows))
		for _, row := range rows {
			item, ok := itemFromObject(row, fields)
			if ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	var objects []map[string]any
	if err := json.Unmarshal(raw, &objects); err == nil {
		out := make([]Item, 0, len(objects))
		for _, row := range objects {
			item, ok := itemFromMap(row)
			if ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	var hosts []string
	if err := json.Unmarshal(raw, &hosts); err == nil {
		out := make([]Item, 0, len(hosts))
		for _, host := range hosts {
			if strings.TrimSpace(host) != "" {
				out = append(out, ItemFromValues(map[string]string{"host": host}))
			}
		}
		return out, nil
	}
	return nil, errors.New("unexpected FOFA results shape")
}

func itemFromObject(row []json.RawMessage, fields []string) (Item, bool) {
	values := map[string]string{}
	for i, field := range fields {
		if i >= len(row) {
			break
		}
		values[field] = rawString(row[i])
	}
	if len(values) == 0 {
		return Item{}, false
	}
	return ItemFromValues(values), true
}

func itemFromMap(row map[string]any) (Item, bool) {
	values := make(map[string]string, len(row))
	for k, v := range row {
		switch t := v.(type) {
		case string:
			values[k] = t
		case float64:
			values[k] = strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			values[k] = strconv.FormatBool(t)
		case nil:
		default:
			b, _ := json.Marshal(t)
			values[k] = string(b)
		}
	}
	if len(values) == 0 {
		return Item{}, false
	}
	return ItemFromValues(values), true
}

func rawString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return strconv.FormatBool(b)
	}
	return ""
}

// ItemFromValues normalizes one field/value row. Values are truncated for
// preview storage; the full response is kept separately by the caller.
func ItemFromValues(values map[string]string) Item {
	raw := map[string]string{}
	for k, v := range values {
		raw[strings.ToLower(strings.TrimSpace(k))] = truncate(v, 4096)
	}
	item := Item{
		Host:     truncate(raw["host"], 512),
		Domain:   truncate(raw["domain"], 255),
		IP:       truncate(raw["ip"], 64),
		Protocol: truncate(strings.ToLower(raw["protocol"]), 32),
		Title:    truncate(raw["title"], 512),
		Server:   truncate(raw["server"], 255),
		ICP:      truncate(raw["icp"], 64),
		Link:     truncate(raw["link"], 2048),
		IconHash: truncate(raw["icon_hash"], 128),
		JARM:     truncate(raw["jarm"], 128),
		CNAME:    truncate(raw["cname"], 255),
		Country:  truncate(raw["country"], 64),
		Province: truncate(raw["province"], 64),
		City:     truncate(raw["city"], 64),
		OS:       truncate(raw["os"], 128),
		Raw:      raw,
	}
	if n, err := strconv.Atoi(strings.TrimSpace(raw["port"])); err == nil && n >= 0 && n <= 65535 {
		item.Port = n
	}
	if t, ok := parseFOFATime(raw["lastupdatetime"]); ok {
		item.ObservedAt = &t
	}
	item.ExternalID = firstNonEmpty(raw["fid"], stableExternalID(item))
	return item
}

func stableExternalID(item Item) string {
	key := strings.Join([]string{
		item.Host, item.Domain, item.IP, strconv.Itoa(item.Port), item.Protocol,
	}, "\x00")
	sum := sha1.Sum([]byte(key))
	return "fofa:" + hex.EncodeToString(sum[:])
}

func parseFOFATime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func truthy(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String() != "0"
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s != "" && s != "false" && s != "0"
	}
	return false
}

// permissionDeniedField extracts the field name from a FOFA plan-permission
// error so Search can retry with that column removed.
func permissionDeniedField(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	message := err.Error()
	for _, pattern := range permissionFieldPatterns {
		if match := pattern.FindStringSubmatch(message); len(match) == 2 {
			return strings.ToLower(strings.TrimSpace(match[1])), true
		}
	}
	return "", false
}

func removeField(fields []string, drop string) []string {
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field != drop {
			out = append(out, field)
		}
	}
	return out
}

// isRateLimited covers FOFA's 45012 response and generic HTTP throttling.
func isRateLimited(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"45012", "请求速度过快", "too many requests", "rate limit", "http 429", "http 503"} {
		if strings.Contains(message, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}
