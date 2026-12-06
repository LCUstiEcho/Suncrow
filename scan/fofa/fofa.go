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
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the public FOFA API origin.
	DefaultBaseURL   = "https://fofa.info"
	maxResponseBytes = 16 << 20
)

// DefaultFields is the conservative field set requested by the UI. Accounts
// with a smaller plan may reject individual fields; callers can narrow it.
var DefaultFields = []string{
	"host", "ip", "port", "protocol", "domain", "title", "server",
	"icp", "lastupdatetime", "link", "icon_hash",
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
	BaseURL    string
	Email      string
	APIKey     string
	HTTPClient *http.Client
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
	ConsumedFPoint float64         `json:"consumed_fpoint"`
	Raw            json.RawMessage `json:"-"`
}

// Info is the account information returned by /api/v1/info/my.
type Info struct {
	Username string  `json:"username"`
	FPoint   float64 `json:"fpoint"`
	VIPLevel int     `json:"vip_level"`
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
	if email == "" || key == "" {
		return nil, fmt.Errorf("%w: FOFA email and API key are required", ErrInvalidQuery)
	}
	q := url.Values{}
	q.Set("email", email)
	q.Set("key", key)
	q.Set("qbase64", base64.StdEncoding.EncodeToString([]byte(query)))
	q.Set("fields", strings.Join(fields, ","))
	q.Set("page", strconv.Itoa(page))
	q.Set("size", strconv.Itoa(size))
	if full {
		q.Set("full", "true")
	}
	endpoint := c.baseURL() + "/api/v1/search/all?" + q.Encode()
	raw, err := c.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	parsed, err := parseSearch(raw, fields)
	if err != nil {
		return nil, err
	}
	parsed.Page = page
	parsed.Size = size
	parsed.Raw = raw
	return parsed, nil
}

// Info verifies credentials without consuming search points.
func (c *Client) Info(ctx context.Context) (*Info, error) {
	email := strings.TrimSpace(c.Email)
	key := strings.TrimSpace(c.APIKey)
	if email == "" || key == "" {
		return nil, fmt.Errorf("%w: FOFA email and API key are required", ErrInvalidQuery)
	}
	q := url.Values{"email": {email}, "key": {key}}
	raw, err := c.get(ctx, c.baseURL()+"/api/v1/info/my?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Error  json.RawMessage `json:"error"`
		ErrMsg string          `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("parse FOFA info response: %w", err)
	}
	if truthy(envelope.Error) {
		return nil, fmt.Errorf("FOFA API error: %s", firstNonEmpty(envelope.ErrMsg, "unknown error"))
	}
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("parse FOFA info response: %w", err)
	}
	return &info, nil
}

func (c *Client) get(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Suncrow/1.0")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("call FOFA API: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read FOFA response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("FOFA response exceeds 16 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, fmt.Errorf("FOFA API returned HTTP %d: %s", resp.StatusCode, snippet)
	}
	return body, nil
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
	return &Result{
		Total:          envelope.Total,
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
