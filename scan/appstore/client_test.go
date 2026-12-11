package appstore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchNormalizesResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("entity"); got != "software" {
			t.Fatalf("entity = %q", got)
		}
		if got := r.URL.Query().Get("country"); got != "CN" {
			t.Fatalf("country = %q", got)
		}
		_, _ = w.Write([]byte(`{"resultCount":1,"results":[{
			"trackId":123456,
			"bundleId":"com.example.app",
			"trackName":"Example App",
			"artistName":"Example Inc.",
			"primaryGenreName":"Business",
			"description":"An example app.",
			"artworkUrl512":"https://example.com/icon.png",
			"trackViewUrl":"https://apps.apple.com/app/id123456",
			"version":"3.2.1"
		}]}`))
	}))
	defer srv.Close()

	apps, total, err := (Client{BaseURL: srv.URL}).Search(context.Background(), "example", "cn", 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(apps) != 1 {
		t.Fatalf("total=%d apps=%d", total, len(apps))
	}
	got := apps[0]
	if got.ExternalID != "123456" || got.Platform != "ios" || got.BundleID != "com.example.app" {
		t.Fatalf("unexpected app: %+v", got)
	}
	if got.Name != "Example App" || got.Developer != "Example Inc." || got.Version != "3.2.1" {
		t.Fatalf("unexpected metadata: %+v", got)
	}
}

func TestSearchRejectsEmptyTerm(t *testing.T) {
	if _, _, err := (Client{}).Search(context.Background(), " ", "cn", 1); err == nil {
		t.Fatal("expected error")
	}
}

func TestPartnerSearchNormalizesAuthorizedEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("platform"); got != "android" {
			t.Fatalf("platform = %q", got)
		}
		if got := r.URL.Query().Get("term"); got != "example" {
			t.Fatalf("term = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Fatalf("authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"total":1,"apps":[{
			"package_name":"com.example.android",
			"app_name":"Example Android",
			"developer_name":"Example Inc.",
			"genre":"Business",
			"logo":"https://example.com/icon.png",
			"url":"https://store.example.com/app/1",
			"latest_version":"1.2.3"
		}]}`))
	}))
	defer srv.Close()

	apps, total, err := PartnerSearch(context.Background(), srv.URL, "secret", "example", "CN", "android", 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(apps) != 1 {
		t.Fatalf("total=%d apps=%d", total, len(apps))
	}
	got := apps[0]
	if got.Platform != "android" || got.Name != "Example Android" ||
		got.BundleID != "com.example.android" || got.Version != "1.2.3" {
		t.Fatalf("unexpected app: %+v", got)
	}
}
