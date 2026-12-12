// Package hunter implements the Qianxin Hunter search API as an asset source.
// It deliberately reuses scan/fofa.Item: the preview/import pipeline only needs
// normalized host/domain/ip/port fields, and keeping one shape avoids a second
// asset-row contract.
package hunter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/assetsource"
	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

// DefaultBaseURL is the public Hunter API endpoint.
const DefaultBaseURL = "https://hunter.qianxin.com"

// ErrMissingAPIKey is returned when the connector is used without credentials.
var ErrMissingAPIKey = errors.New("hunter api key is not configured")

// Client calls the Hunter open API.
type Client struct {
	BaseURL     string
	APIKey      string
	HTTPClient  *http.Client
	Runtime     *assetsource.Runtime
	MinInterval time.Duration
	NoCache     bool
}

// Result is one search page.
type Result struct {
	Total int         `json:"total"`
	Page  int         `json:"page"`
	Size  int         `json:"size"`
	Items []fofa.Item `json:"items"`
}

// Search runs one query page. Hunter expects a base64-encoded query string.
func (c Client) Search(ctx context.Context, query string, page, size int) (*Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	if strings.TrimSpace(c.APIKey) == "" {
		return nil, ErrMissingAPIKey
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 10
	}
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	endpoint, err := url.Parse(base + "/openApi/search")
	if err != nil {
		return nil, err
	}
	params := endpoint.Query()
	params.Set("api-key", strings.TrimSpace(c.APIKey))
	params.Set("search", base64.StdEncoding.EncodeToString([]byte(query)))
	params.Set("page", strconv.Itoa(page))
	params.Set("page_size", strconv.Itoa(size))
	params.Set("is_web", "1")
	endpoint.RawQuery = params.Encode()

	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	rateKey := assetsource.Hash("hunter", base, strings.TrimSpace(c.APIKey))
	cacheKey := assetsource.Hash("hunter", "search", base, strings.TrimSpace(c.APIKey),
		query, strconv.Itoa(page), strconv.Itoa(size))
	ttl := 2 * time.Minute
	if c.NoCache {
		ttl = 0
	}
	resp, err := assetsource.Fetch(ctx, c.Runtime, assetsource.Options{
		Source:      "hunter",
		RateKey:     rateKey,
		CacheKey:    cacheKey,
		TTL:         ttl,
		StaleTTL:    10 * time.Minute,
		MinInterval: c.MinInterval,
		MaxBytes:    8 << 20,
		Cacheable: func(status int, body []byte) bool {
			if status != http.StatusOK {
				return false
			}
			var envelope struct {
				Code int `json:"code"`
			}
			return json.Unmarshal(body, &envelope) == nil && envelope.Code == 200
		},
	}, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		return client.Do(req)
	})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hunter returned HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		c.runtime().RecordError("hunter", err)
		return nil, fmt.Errorf("decode hunter response: %w", err)
	}
	if payload.Code != 200 {
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = "unknown error"
		}
		err := fmt.Errorf("hunter error %d: %s", payload.Code, message)
		c.runtime().RecordError("hunter", err)
		return nil, err
	}
	var data struct {
		Total int              `json:"total"`
		Arr   []map[string]any `json:"arr"`
	}
	if len(payload.Data) > 0 {
		if err := json.Unmarshal(payload.Data, &data); err != nil {
			c.runtime().RecordError("hunter", err)
			return nil, fmt.Errorf("decode hunter data: %w", err)
		}
	}
	out := &Result{Total: data.Total, Page: page, Size: size, Items: make([]fofa.Item, 0, len(data.Arr))}
	for _, row := range data.Arr {
		out.Items = append(out.Items, itemFromRow(row))
	}
	return out, nil
}

func (c Client) runtime() *assetsource.Runtime {
	if c.Runtime != nil {
		return c.Runtime
	}
	return assetsource.Default
}

func itemFromRow(row map[string]any) fofa.Item {
	ip := stringValue(row, "ip")
	port := intValue(row, "port")
	protocol := stringValue(row, "protocol")
	if protocol == "" {
		protocol = stringValue(row, "web_protocol")
	}
	domain := stringValue(row, "domain")
	link := stringValue(row, "url")
	host := ""
	if u, err := url.Parse(link); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	if host == "" {
		host = domain
	}
	if host == "" {
		host = ip
	}
	raw := map[string]string{}
	for _, key := range []string{"domain", "ip", "port", "protocol", "web_title", "url", "server", "os", "country", "province", "city", "updated_at"} {
		if value := stringValue(row, key); value != "" {
			raw[key] = value
		}
	}
	external := stringValue(row, "url")
	if external == "" {
		external = fmt.Sprintf("%s:%d", ip, port)
	}
	return fofa.Item{
		ExternalID: strings.TrimSpace(external),
		Host:       host,
		Domain:     domain,
		IP:         ip,
		Port:       port,
		Protocol:   protocol,
		Title:      stringValue(row, "web_title"),
		Server:     stringValue(row, "server"),
		ObservedAt: parseHunterTime(stringValue(row, "updated_at")),
		Raw:        raw,
	}
}

func parseHunterTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return &parsed
		}
	}
	return nil
}

func stringValue(row map[string]any, key string) string {
	switch value := row[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case json.Number:
		return value.String()
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func intValue(row map[string]any, key string) int {
	switch value := row[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		n, _ := value.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	default:
		return 0
	}
}
