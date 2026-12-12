// Package appstore queries the public Apple App Store search API. It is used
// as a no-key discovery source for iOS app assets; Android and mini programs
// can be imported through the same normalized app row shape.
package appstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/assetsource"
)

const DefaultBaseURL = "https://itunes.apple.com"

var ErrInvalidQuery = errors.New("invalid app store query")

// App is one normalized store result.
type App struct {
	ExternalID  string `json:"external_id"`
	Platform    string `json:"platform"`
	Name        string `json:"name"`
	BundleID    string `json:"bundle_id"`
	Developer   string `json:"developer"`
	Category    string `json:"category"`
	Description string `json:"description"`
	IconURL     string `json:"icon_url"`
	StoreURL    string `json:"store_url"`
	Version     string `json:"version"`
}

// Client calls the iTunes Search API.
type Client struct {
	BaseURL     string
	HTTP        *http.Client
	Runtime     *assetsource.Runtime
	MinInterval time.Duration
	NoCache     bool
}

// PartnerOptions controls pacing and caching for an authorized store endpoint.
type PartnerOptions struct {
	Runtime     *assetsource.Runtime
	MinInterval time.Duration
	CacheTTL    time.Duration
}

// PartnerSearch queries an operator-supplied, authorized store endpoint. The
// contract is deliberately small: the endpoint accepts term/country/limit/
// platform (either as query parameters or as {placeholders} in the URL) and
// returns an array, {"results":[...]}, {"apps":[...]} or {"data":[...]}.
// Suncrow never scrapes a store that has no authorized API.
func PartnerSearch(ctx context.Context, baseURL, apiKey, term, country, platform string, limit int) ([]App, int, error) {
	return PartnerSearchWithOptions(ctx, baseURL, apiKey, term, country, platform, limit,
		PartnerOptions{CacheTTL: 5 * time.Minute})
}

// PartnerSearchWithOptions is PartnerSearch with explicit runtime controls.
func PartnerSearchWithOptions(
	ctx context.Context,
	baseURL, apiKey, term, country, platform string,
	limit int,
	opts PartnerOptions,
) ([]App, int, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, 0, fmt.Errorf("%w: term is required", ErrInvalidQuery)
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, 0, fmt.Errorf("%w: an authorized store endpoint is required", ErrInvalidQuery)
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 200 {
		limit = 200
	}
	country = strings.ToUpper(strings.TrimSpace(country))
	if country == "" {
		country = "CN"
	}
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == "" {
		platform = "android"
	}
	endpoint := base
	if strings.Contains(endpoint, "{term}") {
		replacer := strings.NewReplacer(
			"{term}", url.QueryEscape(term),
			"{country}", url.QueryEscape(country),
			"{platform}", url.QueryEscape(platform),
			"{limit}", strconv.Itoa(limit),
		)
		endpoint = replacer.Replace(endpoint)
	} else {
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, 0, err
		}
		q := u.Query()
		q.Set("term", term)
		q.Set("country", country)
		q.Set("platform", platform)
		q.Set("limit", strconv.Itoa(limit))
		u.RawQuery = q.Encode()
		endpoint = u.String()
	}
	client := &http.Client{Timeout: 25 * time.Second}
	runtime := opts.Runtime
	if runtime == nil {
		runtime = assetsource.Default
	}
	rateKey := assetsource.Hash("appstore", base, strings.TrimSpace(apiKey))
	cacheKey := assetsource.Hash("appstore", "partner", base, strings.TrimSpace(apiKey),
		term, country, platform, strconv.Itoa(limit))
	resp, err := assetsource.Fetch(ctx, runtime, assetsource.Options{
		Source:      "appstore",
		RateKey:     rateKey,
		CacheKey:    cacheKey,
		TTL:         opts.CacheTTL,
		StaleTTL:    30 * time.Minute,
		MinInterval: opts.MinInterval,
		MaxBytes:    8 << 20,
		Cacheable:   cacheablePartnerResponse,
	}, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Suncrow asset discovery")
		if key := strings.TrimSpace(apiKey); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("X-API-Key", key)
		}
		return client.Do(req)
	})
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("store endpoint returned %d: %s", resp.StatusCode, truncate(string(resp.Body), 200))
	}
	var decoded any
	if err := json.Unmarshal(resp.Body, &decoded); err != nil {
		runtime.RecordError("appstore", err)
		return nil, 0, fmt.Errorf("decode store response: %w", err)
	}
	rows, total := partnerRows(decoded)
	out := make([]App, 0, len(rows))
	for _, row := range rows {
		app := App{
			ExternalID:  pickString(row, "external_id", "id", "app_id", "trackId", "package_name"),
			Platform:    firstNonEmpty(pickString(row, "platform", "os"), platform),
			Name:        pickString(row, "name", "trackName", "app_name", "title"),
			BundleID:    pickString(row, "bundle_id", "bundleId", "package_name", "package"),
			Developer:   pickString(row, "developer", "artistName", "developer_name", "publisher"),
			Category:    pickString(row, "category", "primaryGenreName", "genre"),
			Description: pickString(row, "description", "summary"),
			IconURL:     pickString(row, "icon_url", "artworkUrl512", "icon", "logo"),
			StoreURL:    pickString(row, "store_url", "trackViewUrl", "url"),
			Version:     pickString(row, "version", "latest_version"),
		}
		if strings.TrimSpace(app.Name) == "" {
			if app.BundleID == "" {
				continue
			}
			app.Name = app.BundleID
		}
		out = append(out, app)
	}
	if total <= 0 {
		total = len(out)
	}
	return out, total, nil
}

func cacheablePartnerResponse(status int, body []byte) bool {
	if status < 200 || status >= 300 {
		return false
	}
	var envelope map[string]any
	if json.Unmarshal(body, &envelope) != nil {
		return true
	}
	if raw, ok := envelope["error"]; ok {
		switch value := raw.(type) {
		case bool:
			if value {
				return false
			}
		case string:
			if strings.TrimSpace(value) != "" {
				return false
			}
		}
	}
	if raw, ok := envelope["code"]; ok {
		if code := numberValue(raw); code != 0 && code != 200 {
			return false
		}
	}
	return true
}

func partnerRows(decoded any) ([]map[string]any, int) {
	switch value := decoded.(type) {
	case []any:
		return toObjectRows(value), 0
	case map[string]any:
		for _, key := range []string{"results", "apps", "data", "items"} {
			if list, ok := value[key].([]any); ok {
				total := int(numberValue(value["total"]))
				if total == 0 {
					total = int(numberValue(value["count"]))
				}
				return toObjectRows(list), total
			}
		}
	}
	return nil, 0
}

func toObjectRows(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if row, ok := item.(map[string]any); ok {
			out = append(out, row)
		}
	}
	return out
}

func pickString(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if raw, ok := row[key]; ok {
			switch value := raw.(type) {
			case string:
				if strings.TrimSpace(value) != "" {
					return strings.TrimSpace(value)
				}
			case json.Number:
				return value.String()
			case float64:
				if value == float64(int64(value)) {
					return strconv.FormatInt(int64(value), 10)
				}
			}
		}
	}
	return ""
}

func numberValue(raw any) float64 {
	switch value := raw.(type) {
	case float64:
		return value
	case json.Number:
		n, _ := value.Float64()
		return n
	case string:
		n, _ := strconv.ParseFloat(value, 64)
		return n
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

type searchResponse struct {
	ResultCount int `json:"resultCount"`
	Results     []struct {
		TrackID      json.Number `json:"trackId"`
		BundleID     string      `json:"bundleId"`
		TrackName    string      `json:"trackName"`
		ArtistName   string      `json:"artistName"`
		PrimaryGenre string      `json:"primaryGenreName"`
		Description  string      `json:"description"`
		ArtworkURL   string      `json:"artworkUrl512"`
		TrackViewURL string      `json:"trackViewUrl"`
		Version      string      `json:"version"`
		Kind         string      `json:"kind"`
		WrapperType  string      `json:"wrapperType"`
	} `json:"results"`
}

// Search returns up to limit iOS software results for term in country.
func (c Client) Search(ctx context.Context, term, country string, limit int) ([]App, int, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, 0, fmt.Errorf("%w: term is required", ErrInvalidQuery)
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 200 {
		limit = 200
	}
	country = strings.ToUpper(strings.TrimSpace(country))
	if country == "" {
		country = "CN"
	}
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	q := url.Values{}
	q.Set("term", term)
	q.Set("country", country)
	q.Set("entity", "software")
	q.Set("limit", strconv.Itoa(limit))
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	ttl := 10 * time.Minute
	if c.NoCache {
		ttl = 0
	}
	rateKey := assetsource.Hash("appstore", base)
	cacheKey := assetsource.Hash("appstore", "itunes", base, term, country, strconv.Itoa(limit))
	resp, err := assetsource.Fetch(ctx, c.Runtime, assetsource.Options{
		Source:      "appstore",
		RateKey:     rateKey,
		CacheKey:    cacheKey,
		TTL:         ttl,
		StaleTTL:    30 * time.Minute,
		MinInterval: c.MinInterval,
		MaxBytes:    4 << 20,
	}, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/search?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Suncrow asset discovery")
		return httpClient.Do(req)
	})
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("app store returned %d: %s", resp.StatusCode, truncate(string(resp.Body), 200))
	}
	var decoded searchResponse
	if err := json.Unmarshal(resp.Body, &decoded); err != nil {
		c.runtime().RecordError("appstore", err)
		return nil, 0, fmt.Errorf("decode app store response: %w", err)
	}
	out := make([]App, 0, len(decoded.Results))
	for _, row := range decoded.Results {
		name := strings.TrimSpace(row.TrackName)
		if name == "" {
			continue
		}
		out = append(out, App{
			ExternalID:  strings.TrimSpace(row.TrackID.String()),
			Platform:    "ios",
			Name:        name,
			BundleID:    strings.TrimSpace(row.BundleID),
			Developer:   strings.TrimSpace(row.ArtistName),
			Category:    strings.TrimSpace(row.PrimaryGenre),
			Description: strings.TrimSpace(row.Description),
			IconURL:     strings.TrimSpace(row.ArtworkURL),
			StoreURL:    strings.TrimSpace(row.TrackViewURL),
			Version:     strings.TrimSpace(row.Version),
		})
	}
	return out, decoded.ResultCount, nil
}

func (c Client) runtime() *assetsource.Runtime {
	if c.Runtime != nil {
		return c.Runtime
	}
	return assetsource.Default
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
