package fofa

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchBuildsQueryAndParsesRows(t *testing.T) {
	var gotQuery string
	var gotFields string
	var gotPage, gotSize, gotFull string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/all" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		raw, err := base64.StdEncoding.DecodeString(q.Get("qbase64"))
		if err != nil {
			t.Fatalf("qbase64: %v", err)
		}
		gotQuery = string(raw)
		gotFields = q.Get("fields")
		gotPage, gotSize, gotFull = q.Get("page"), q.Get("size"), q.Get("full")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":           false,
			"total":           2,
			"page":            1,
			"size":            2,
			"consumed_fpoint": 1,
			"results": [][]string{
				{"https://app.example.com", "198.51.100.7", "443", "https", "Example", "nginx", "2026-12-01 10:00:00"},
				{"api.example.com", "198.51.100.8", "80", "http", "API", "caddy", ""},
			},
		})
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Email: "user@example.com", APIKey: "secret", HTTPClient: srv.Client()}
	fields := []string{"host", "ip", "port", "protocol", "title", "server", "lastupdatetime"}
	res, err := c.Search(context.Background(), `domain="example.com"`, fields, 1, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != `domain="example.com"` || gotFields != strings.Join(fields, ",") {
		t.Fatalf("query=%q fields=%q", gotQuery, gotFields)
	}
	if gotPage != "1" || gotSize != "2" || gotFull != "true" {
		t.Fatalf("page=%q size=%q full=%q", gotPage, gotSize, gotFull)
	}
	if res.Total != 2 || len(res.Items) != 2 || res.ConsumedFPoint != 1 {
		t.Fatalf("result = %+v", res)
	}
	first := res.Items[0]
	if first.Host != "https://app.example.com" || first.Port != 443 || first.Protocol != "https" || first.Title != "Example" {
		t.Fatalf("first item = %+v", first)
	}
	if first.ObservedAt == nil || first.ExternalID == "" {
		t.Fatalf("missing observed_at/external_id: %+v", first)
	}
}

func TestSearchRejectsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"invalid key"}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Email: "u", APIKey: "k", HTTPClient: srv.Client()}
	if _, err := c.Search(context.Background(), "app=\"nginx\"", nil, 1, 10, false); err == nil || !strings.Contains(err.Error(), "invalid key") {
		t.Fatalf("error = %v", err)
	}
}

func TestSearchRejectsUnknownField(t *testing.T) {
	if _, err := NormalizeFields([]string{"host", "not_a_field"}); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/info/my" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "username": "acme", "fpoint": 123, "vip_level": 2})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Email: "u", APIKey: "k", HTTPClient: srv.Client()}
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Username != "acme" || info.FPoint != 123 || info.VIPLevel != 2 {
		t.Fatalf("info = %+v", info)
	}
}
