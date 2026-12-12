package assetsource

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{},
	}
}

func TestFetchCachesSuccessfulResponse(t *testing.T) {
	rt := NewRuntime(4)
	calls := 0
	do := func(context.Context) (*http.Response, error) {
		calls++
		return response(http.StatusOK, `{"ok":true}`), nil
	}
	opts := Options{Source: "test", RateKey: "k", CacheKey: "cache", TTL: time.Minute}
	first, err := Fetch(context.Background(), rt, opts, do)
	if err != nil || first.CacheHit {
		t.Fatalf("first fetch: %+v %v", first, err)
	}
	second, err := Fetch(context.Background(), rt, opts, do)
	if err != nil || !second.CacheHit {
		t.Fatalf("second fetch: %+v %v", second, err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	stats := rt.Snapshot("test")
	if stats.Requests != 1 || stats.CacheHits != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestFetchDoesNotCacheRejectedBody(t *testing.T) {
	rt := NewRuntime(4)
	calls := 0
	do := func(context.Context) (*http.Response, error) {
		calls++
		return response(http.StatusOK, `{"error":true}`), nil
	}
	opts := Options{
		Source: "test", RateKey: "k", CacheKey: "cache", TTL: time.Minute,
		Cacheable: func(_ int, body []byte) bool {
			return !strings.Contains(string(body), `"error":true`)
		},
	}
	for i := 0; i < 2; i++ {
		if _, err := Fetch(context.Background(), rt, opts, do); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestFetchRateLimit(t *testing.T) {
	rt := NewRuntime(4)
	do := func(context.Context) (*http.Response, error) {
		return response(http.StatusOK, `{}`), nil
	}
	opts := Options{Source: "test", RateKey: "k", MinInterval: 40 * time.Millisecond}
	start := time.Now()
	for i := 0; i < 2; i++ {
		if _, err := Fetch(context.Background(), rt, opts, do); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 30*time.Millisecond {
		t.Fatalf("elapsed = %v, expected rate limiting", elapsed)
	}
	if stats := rt.Snapshot("test"); stats.RateWaits != 1 {
		t.Fatalf("rate waits = %d", stats.RateWaits)
	}
}

func TestFetchRecordsHTTPFailure(t *testing.T) {
	rt := NewRuntime(4)
	do := func(context.Context) (*http.Response, error) {
		return response(http.StatusBadGateway, `upstream down`), nil
	}
	resp, err := Fetch(context.Background(), rt, Options{Source: "test"}, do)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	stats := rt.Snapshot("test")
	if stats.Failures != 1 || !strings.Contains(stats.LastError, "502") {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestRecordErrorCountsAPIFailure(t *testing.T) {
	rt := NewRuntime(4)
	rt.RecordError("test", io.ErrUnexpectedEOF)
	stats := rt.Snapshot("test")
	if stats.Failures != 1 || stats.LastError == "" || stats.LastErrorAt == nil {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestCacheHonorsByteLimit(t *testing.T) {
	rt := NewRuntimeWithLimits(4, 6)
	rt.cacheSet("first", http.StatusOK, []byte("1234"), time.Minute)
	rt.cacheSet("second", http.StatusOK, []byte("5678"), time.Minute)
	if entries := rt.CacheEntries(); entries != 1 {
		t.Fatalf("cache entries = %d, want 1", entries)
	}
	if _, ok := rt.cacheGet("first"); ok {
		t.Fatal("oldest entry was not evicted")
	}
	rt.cacheSet("too-large", http.StatusOK, []byte("1234567"), time.Minute)
	if entries := rt.CacheEntries(); entries != 1 {
		t.Fatalf("oversized body changed cache entries to %d", entries)
	}
}

func TestHashIsStableAndDistinct(t *testing.T) {
	if Hash("a", "b") != Hash("a", "b") {
		t.Fatal("hash is not stable")
	}
	if Hash("a", "b") == Hash("a", "c") {
		t.Fatal("hash collision")
	}
}
