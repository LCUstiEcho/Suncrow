// Package icp looks up Chinese ICP filing records through an operator-supplied
// HTTP endpoint. There is no official public query API, so the connector stays
// provider-neutral: the endpoint can be a URL template containing {domain}, and
// the response may use any of the common JSON field names.
package icp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/assetsource"
)

var (
	ErrNotConfigured = errors.New("ICP provider is not configured")
	ErrNoRecord      = errors.New("no ICP record found")
)

// Record is one normalized ICP filing.
type Record struct {
	Domain  string `json:"domain"`
	ICP     string `json:"icp"`
	Company string `json:"company"`
}

// Client calls one provider endpoint.
type Client struct {
	Endpoint    string
	APIKey      string
	HTTP        *http.Client
	Runtime     *assetsource.Runtime
	MinInterval time.Duration
	NoCache     bool
}

// Lookup queries one domain.
func (c Client) Lookup(ctx context.Context, domain string) (Record, error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" {
		return Record{}, fmt.Errorf("%w: domain is required", ErrNoRecord)
	}
	endpoint := strings.TrimSpace(c.Endpoint)
	if endpoint == "" {
		return Record{}, ErrNotConfigured
	}
	if strings.Contains(endpoint, "{domain}") {
		endpoint = strings.ReplaceAll(endpoint, "{domain}", url.QueryEscape(domain))
	} else {
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		endpoint += sep + "domain=" + url.QueryEscape(domain)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	ttl := time.Hour
	if c.NoCache {
		ttl = 0
	}
	rateKey := assetsource.Hash("icp", endpoint, strings.TrimSpace(c.APIKey))
	cacheKey := assetsource.Hash("icp", endpoint, strings.TrimSpace(c.APIKey), domain)
	resp, err := assetsource.Fetch(ctx, c.Runtime, assetsource.Options{
		Source:      "icp",
		RateKey:     rateKey,
		CacheKey:    cacheKey,
		TTL:         ttl,
		StaleTTL:    6 * time.Hour,
		MinInterval: c.MinInterval,
		MaxBytes:    1 << 20,
	}, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Suncrow ICP lookup")
		if key := strings.TrimSpace(c.APIKey); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		return httpClient.Do(req)
	})
	if err != nil {
		return Record{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Record{}, fmt.Errorf("ICP provider returned %d: %s", resp.StatusCode, truncate(string(resp.Body), 200))
	}
	rec, ok := parseRecord(resp.Body, domain)
	if !ok {
		return Record{}, ErrNoRecord
	}
	return rec, nil
}

var icpKeys = []string{
	"icp", "icp_code", "icpCode", "icpcode", "icp_number", "icpNumber", "icpnumber",
	"beian", "beianhao", "beianHao", "license", "number",
}
var companyKeys = []string{
	"unit_name", "unitName", "unitname", "company", "company_name", "companyName",
	"companyname", "unit", "owner", "name",
}

func parseRecord(body []byte, domain string) (Record, bool) {
	body = []byte(strings.TrimSpace(string(body)))
	if len(body) == 0 {
		return Record{}, false
	}
	if body[0] == '"' {
		var s string
		if json.Unmarshal(body, &s) == nil && looksLikeICP(s) {
			return Record{Domain: domain, ICP: strings.TrimSpace(s)}, true
		}
		return Record{}, false
	}
	var value any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		if looksLikeICP(string(body)) {
			return Record{Domain: domain, ICP: strings.TrimSpace(string(body))}, true
		}
		return Record{}, false
	}
	return walkRecord(value, domain, 0)
}

func walkRecord(value any, domain string, depth int) (Record, bool) {
	if depth > 4 {
		return Record{}, false
	}
	switch v := value.(type) {
	case map[string]any:
		rec := Record{Domain: domain}
		for _, key := range icpKeys {
			if s, ok := stringValue(v[key]); ok && looksLikeICP(s) {
				rec.ICP = s
				break
			}
		}
		for _, key := range companyKeys {
			if s, ok := stringValue(v[key]); ok && s != "" {
				rec.Company = s
				break
			}
		}
		if s, ok := stringValue(v["domain"]); ok && s != "" {
			rec.Domain = s
		}
		if s, ok := stringValue(v["url"]); ok && s != "" && rec.Domain == domain {
			rec.Domain = s
		}
		if rec.ICP != "" {
			return rec, true
		}
		for _, key := range []string{"data", "result", "results", "records", "items"} {
			if nested, ok := v[key]; ok {
				if rec, found := walkRecord(nested, domain, depth+1); found {
					return rec, true
				}
			}
		}
	case []any:
		for _, item := range v {
			if rec, found := walkRecord(item, domain, depth+1); found {
				return rec, true
			}
		}
	}
	return Record{}, false
}

func stringValue(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v), true
	case json.Number:
		return v.String(), true
	}
	return "", false
}

func looksLikeICP(s string) bool {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" || len(s) > 80 {
		return false
	}
	return strings.Contains(s, "ICP") || strings.Contains(s, "备案") || strings.Contains(s, "备")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
