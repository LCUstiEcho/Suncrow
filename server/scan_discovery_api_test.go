package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanDiscoveryProviderAPIWriteOnly(t *testing.T) {
	h := newScanAPIHarness(t)
	const secret = "shodan-secret-for-api-test"
	rawYAML := "shodan:\n  - " + secret + "\nfofa:\n  - user@example.com:fofa-key\n"
	rec, _ := h.do(http.MethodPut, "/api/scan/discovery-providers", h.token, map[string]any{
		"enabled": true, "yaml": rawYAML,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("put: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec, out := h.do(http.MethodGet, "/api/scan/discovery-providers", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("panel response leaked a provider credential")
	}
	if enabled, _ := out["enabled"].(bool); !enabled {
		t.Fatalf("enabled = %v", out["enabled"])
	}
	providers, _ := out["providers"].([]any)
	if len(providers) != 2 {
		t.Fatalf("providers = %#v", out["providers"])
	}

	rec, _ = h.do(http.MethodPut, "/api/scan/discovery-providers", h.token, map[string]any{
		"enabled": true, "yaml": "not-a-provider:\n  - x\n",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider must be rejected: status=%d", rec.Code)
	}
}

func TestScanNodeDiscoveryProvidersEndpoint(t *testing.T) {
	h := newScanAPIHarness(t)
	store := h.s.scanStore()
	reg, _, err := store.CreateRegistrationToken("provider-test", nil, time.Hour, 1, 0)
	if err != nil {
		t.Fatalf("registration token: %v", err)
	}
	_, nodeToken, err := store.RegisterScanNode(reg, scan.NodeRegisterRequest{
		Name: "provider-test", InstanceID: "provider-test-instance", Version: "test",
	})
	if err != nil {
		t.Fatalf("register node: %v", err)
	}
	if _, err := store.SaveScanDiscoveryConfig(db.ScanDiscoverySubfinder, true, map[string][]string{
		"shodan": {"node-secret"},
	}, "tester"); err != nil {
		t.Fatalf("save config: %v", err)
	}

	req, _ := http.NewRequest(http.MethodGet, "/api/scan-node/v1/discovery-providers", nil)
	req.Header.Set("Authorization", "Bearer "+nodeToken)
	rr := httptest.NewRecorder()
	h.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "node-secret") {
		t.Fatalf("node config: status=%d body=%s", rr.Code, rr.Body.String())
	}

	if _, err := store.SaveScanDiscoveryConfig(db.ScanDiscoverySubfinder, false, map[string][]string{
		"shodan": {"node-secret"},
	}, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	rr = httptest.NewRecorder()
	h.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("disabled config must return 204, got %d", rr.Code)
	}
}
