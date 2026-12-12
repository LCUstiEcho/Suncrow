package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestControlPlaneStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := writeControlPlaneState(dir, "https://panel.example.com/"); err != nil {
		t.Fatal(err)
	}
	got, err := readControlPlaneState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://panel.example.com" {
		t.Fatalf("state = %q", got)
	}
	if mode := fileMode(t, filepath.Join(dir, controlPlaneStateFile)); mode != 0o600 {
		t.Fatalf("state mode = %o, want 600", mode)
	}
}

func TestApplyAdvertisedControlPlaneSwitchesAfterProbe(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	newPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer newPanel.Close()
	oldPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"commands":          []any{},
			"control_plane_url": newPanel.URL,
		})
	}))
	defer oldPanel.Close()

	dir := t.TempDir()
	c := &nodeClient{
		cfg:  config{controlPlane: oldPanel.URL, stateDir: dir, instanceID: "node-1", nodeToken: "token"},
		http: &http.Client{Timeout: 5 * time.Second},
	}
	if err := c.heartbeat(context.Background()); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if got := c.controlPlaneURL(); got != newPanel.URL {
		t.Fatalf("control plane = %q, want %q", got, newPanel.URL)
	}
	if got, err := readControlPlaneState(dir); err != nil {
		t.Fatal(err)
	} else if got != newPanel.URL {
		t.Fatalf("persisted endpoint = %q, want %q", got, newPanel.URL)
	}
}

func TestApplyAdvertisedControlPlaneKeepsOldWhenProbeFails(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	newPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
	}))
	defer newPanel.Close()

	dir := t.TempDir()
	c := &nodeClient{
		cfg:  config{controlPlane: "https://old.example.com", stateDir: dir, instanceID: "node-1", nodeToken: "token"},
		http: &http.Client{Timeout: 5 * time.Second},
	}
	c.applyAdvertisedControlPlane(context.Background(), newPanel.URL)
	if got := c.controlPlaneURL(); got != "https://old.example.com" {
		t.Fatalf("control plane moved to unreachable endpoint: %q", got)
	}
	if got, err := readControlPlaneState(dir); err != nil {
		t.Fatal(err)
	} else if got != "" {
		t.Fatalf("unexpected persisted endpoint %q", got)
	}
}

func TestApplyAdvertisedControlPlaneRejectsPublicHTTP(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	c := &nodeClient{
		cfg:  config{controlPlane: "https://old.example.com", stateDir: t.TempDir()},
		http: &http.Client{Timeout: time.Second},
	}
	c.applyAdvertisedControlPlane(context.Background(), "http://8.8.8.8:8787")
	if got := c.controlPlaneURL(); got != "https://old.example.com" {
		t.Fatalf("control plane moved to public HTTP: %q", got)
	}
}

func TestTryFallbackControlPlaneUsesReachableInstallEndpoint(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fallback.Close()

	dir := t.TempDir()
	c := &nodeClient{
		cfg:                  config{controlPlane: "http://127.0.0.1:1", stateDir: dir},
		fallbackControlPlane: fallback.URL,
		http:                 &http.Client{Timeout: 5 * time.Second},
	}
	c.controlPlane = "https://broken.example.com"
	c.tryFallbackControlPlane(context.Background())
	if got := c.controlPlaneURL(); got != fallback.URL {
		t.Fatalf("control plane = %q, want fallback %q", got, fallback.URL)
	}
	if got, err := readControlPlaneState(dir); err != nil {
		t.Fatal(err)
	} else if got != fallback.URL {
		t.Fatalf("persisted fallback = %q", got)
	}
}

func TestTryFallbackControlPlaneKeepsCurrentWhenFallbackFails(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
	}))
	defer fallback.Close()

	c := &nodeClient{
		cfg:                  config{controlPlane: "https://broken.example.com", stateDir: t.TempDir()},
		fallbackControlPlane: fallback.URL,
		http:                 &http.Client{Timeout: 5 * time.Second},
	}
	c.controlPlane = "https://broken.example.com"
	c.tryFallbackControlPlane(context.Background())
	if got := c.controlPlaneURL(); got != "https://broken.example.com" {
		t.Fatalf("control plane moved to unhealthy fallback: %q", got)
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
