package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A connection test must surface the gateway's HTTP status and error body.
// Without this, every 4xx collapses to a short SDK message and the UI cannot
// tell an invalid key from a missing OpenCode session header.
func TestConnectionIncludesCapturedHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"authentication_error","message":"Invalid credential"}}`))
	}))
	defer server.Close()

	cfg := ConfigFrom("openai", "glm-5.3", server.URL+"/v1", "oc_sk_synthetic", "")
	cfg.Stream = false
	cfg.Retry.ConnectAttempts = -1
	_, _, err := TestConnection(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected the 401 to fail the connection test")
	}
	for _, want := range []string{"401", "authentication_error", "Invalid credential"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want substring %q", err, want)
		}
	}
}
