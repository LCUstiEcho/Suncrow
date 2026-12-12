package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetIngestSendSignsPayload(t *testing.T) {
	t.Setenv("SUNCROW_INGEST_HOOK_ALLOW_LOCAL", "1")
	var (
		gotBody []byte
		gotReq  *http.Request
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq = r.Clone(context.Background())
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := &db.AssetIngestHookConfig{
		ID: 7, Name: "test", URL: srv.URL, Secret: "s3cret",
		Headers: map[string]string{"X-Custom": "yes"}, TimeoutMS: 3000, MaxAttempts: 3,
	}
	status, err := newAssetIngestDispatcher(&Server{}).send(context.Background(), cfg, 42, []byte(`{"event":"asset.discovered"}`))
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusNoContent {
		t.Fatalf("status = %d", status)
	}
	if gotReq == nil || gotReq.Method != http.MethodPost {
		t.Fatalf("request = %+v", gotReq)
	}
	if gotReq.Header.Get("X-Custom") != "yes" || gotReq.Header.Get("X-Suncrow-Delivery") != "42" {
		t.Fatalf("headers = %+v", gotReq.Header)
	}
	timestamp := gotReq.Header.Get("X-Suncrow-Timestamp")
	signature := gotReq.Header.Get("X-Suncrow-Signature")
	mac := hmac.New(sha256.New, []byte(cfg.Secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(gotBody)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if signature != want {
		t.Fatalf("signature = %q, want %q", signature, want)
	}
}

func TestAssetIngestRejectsLoopbackByDefault(t *testing.T) {
	t.Setenv("SUNCROW_INGEST_HOOK_ALLOW_LOCAL", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := &db.AssetIngestHookConfig{ID: 1, Name: "loopback", URL: srv.URL, TimeoutMS: 2000, MaxAttempts: 1}
	if _, err := newAssetIngestDispatcher(&Server{}).send(context.Background(), cfg, 1, []byte(`{}`)); err == nil {
		t.Fatal("loopback hook should be rejected unless SUNCROW_INGEST_HOOK_ALLOW_LOCAL is set")
	}
}
