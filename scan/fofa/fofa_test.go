package fofa

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
		if r.URL.Query().Get("email") != "" {
			t.Fatalf("key-only info sent email=%q", r.URL.Query().Get("email"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false, "email": "z***m", "username": "acme", "fofa_point": 20258,
			"remain_api_query": 9996, "remain_api_data": 99992, "vip_level": 11,
			"isvip": true, "expiration": "2027-12-02",
		})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()}
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Username != "acme" || info.FPoint != 20258 || info.VIPLevel != 11 ||
		info.RemainAPIQuery != 9996 || info.RemainAPIData != 99992 || !info.IsVIP {
		t.Fatalf("info = %+v", info)
	}
}

func TestSearchKeyOnlyUsesSizeAsTotal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("email") != "" {
			t.Fatalf("key-only search sent email=%q", q.Get("email"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false, "size": 68, "page": 1, "consumed_fpoint": 0,
			"results": [][]string{{"https://www.example.com", "104.20.23.154", "443", "https", "example.com", "Example Domain", "cloudflare", "", "https://www.example.com"}},
		})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()}
	result, err := c.Search(context.Background(), `domain="example.com"`, nil, 1, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 68 || len(result.Items) != 1 || result.Items[0].Port != 443 {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Fields) == 0 || result.Fields[0] != "host" {
		t.Fatalf("effective fields = %v", result.Fields)
	}
}

func TestSearchDropsForbiddenField(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fields := r.URL.Query().Get("fields")
		if strings.Contains(fields, "lastupdatetime") {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001] 没有权限搜索lastupdatetime字段"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false, "size": 1,
			"results": [][]string{{"example.com", "198.51.100.1"}},
		})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()}
	result, err := c.Search(context.Background(), `domain="example.com"`,
		[]string{"host", "ip", "lastupdatetime"}, 1, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if len(result.Fields) != 2 || result.Fields[0] != "host" || result.Fields[1] != "ip" {
		t.Fatalf("effective fields = %v", result.Fields)
	}
	if len(result.DroppedFields) != 1 || result.DroppedFields[0] != "lastupdatetime" {
		t.Fatalf("dropped fields = %v", result.DroppedFields)
	}
}

func TestSearchRetriesRateLimit(t *testing.T) {
	oldDelay := RetryBaseDelay
	RetryBaseDelay = time.Millisecond
	t.Cleanup(func() { RetryBaseDelay = oldDelay })
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[45012] 请求速度过快"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false, "size": 1,
			"results": [][]string{{"example.com", "198.51.100.1"}},
		})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()}
	result, err := c.Search(context.Background(), `domain="example.com"`, []string{"host", "ip"}, 1, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || result.Total != 1 || len(result.Items) != 1 {
		t.Fatalf("calls=%d result=%+v", calls, result)
	}
}
