package hunter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchEncodesQueryAndMapsRows(t *testing.T) {
	const query = `domain="example.com"`
	var (
		gotSearch string
		gotKey    string
		gotPage   string
		gotSize   string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSearch = r.URL.Query().Get("search")
		gotKey = r.URL.Query().Get("api-key")
		gotPage = r.URL.Query().Get("page")
		gotSize = r.URL.Query().Get("page_size")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200, "message": "success",
			"data": map[string]any{
				"total": 12,
				"arr": []map[string]any{{
					"domain": "example.com", "ip": "203.0.113.10", "port": 443,
					"protocol": "https", "web_title": "Example",
					"url": "https://example.com/login", "server": "nginx",
					"updated_at": "2026-01-02 03:04:05",
				}},
			},
		})
	}))
	defer server.Close()

	result, err := (Client{BaseURL: server.URL, APIKey: "test-key"}).Search(context.Background(), query, 2, 50)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotKey != "test-key" || gotPage != "2" || gotSize != "50" {
		t.Fatalf("params key=%q page=%q size=%q", gotKey, gotPage, gotSize)
	}
	if want := base64.StdEncoding.EncodeToString([]byte(query)); gotSearch != want {
		t.Fatalf("search=%q, want base64 %q", gotSearch, want)
	}
	if result.Total != 12 || len(result.Items) != 1 {
		t.Fatalf("result = %+v", result)
	}
	item := result.Items[0]
	if item.Host != "example.com" || item.IP != "203.0.113.10" || item.Port != 443 ||
		item.Protocol != "https" || item.Title != "Example" || item.Server != "nginx" {
		t.Fatalf("item = %+v", item)
	}
	if item.ObservedAt == nil {
		t.Fatal("observed_at was not parsed")
	}
}

func TestSearchRequiresAPIKey(t *testing.T) {
	if _, err := (Client{}).Search(context.Background(), "ip=1.1.1.1", 1, 10); err != ErrMissingAPIKey {
		t.Fatalf("err = %v, want ErrMissingAPIKey", err)
	}
}

func TestSearchReportsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "invalid key"})
	}))
	defer server.Close()
	if _, err := (Client{BaseURL: server.URL, APIKey: "bad"}).Search(context.Background(), "ip=1.1.1.1", 1, 10); err == nil {
		t.Fatal("expected an API error")
	}
}
