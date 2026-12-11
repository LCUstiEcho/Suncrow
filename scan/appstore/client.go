// Package appstore queries the public Apple App Store search API. It is used
// as a no-key discovery source for iOS app assets; Android and mini programs
// can be imported through the same normalized app row shape.
package appstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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
	BaseURL string
	HTTP    *http.Client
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/search?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Suncrow asset discovery")
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("app store returned %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	var decoded searchResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
