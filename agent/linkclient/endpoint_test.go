package linkclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistWelcomeEndpoint(t *testing.T) {
	dir := t.TempDir()
	identity := &Identity{
		PanelURL:      "https://10.0.0.5:8443",
		RunnerID:      "runner-1",
		Name:          "edge-1",
		CompanyID:     7,
		ExecutionMode: "tunnel",
		BuildChannel:  "modern",
		CAPin:         "sha256:" + "a",
		Capacity:      4,
		EnrolledAt:    time.Unix(1, 0).UTC(),
	}
	raw, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, identityFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := persistWelcomeEndpoint(dir, identity, "https://panel.example.com:8443/")
	if err != nil {
		t.Fatalf("persistWelcomeEndpoint: %v", err)
	}
	if !changed {
		t.Fatal("expected the endpoint to change")
	}
	stored, err := os.ReadFile(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	var got Identity
	if err := json.Unmarshal(stored, &got); err != nil {
		t.Fatal(err)
	}
	if got.PanelURL != "https://10.0.0.5:8443" {
		t.Fatalf("panel_url = %q", got.PanelURL)
	}
	if got.PanelCandidate != "https://panel.example.com:8443" {
		t.Fatalf("panel_candidate = %q", got.PanelCandidate)
	}
	if got.RunnerID != identity.RunnerID || got.CAPin != identity.CAPin || got.CompanyID != identity.CompanyID {
		t.Fatalf("identity fields changed: %+v", got)
	}

	changed, err = persistWelcomeEndpoint(dir, identity, "https://panel.example.com:8443")
	if err != nil {
		t.Fatalf("idempotent persist: %v", err)
	}
	if changed {
		t.Fatal("same endpoint should not rewrite the identity")
	}

	changed, err = persistWelcomeEndpoint(dir, identity, "https://10.0.0.5:8443")
	if err != nil {
		t.Fatalf("clear candidate: %v", err)
	}
	if !changed || identity.PanelCandidate != "" {
		t.Fatalf("candidate was not cleared: %+v", identity)
	}

	if _, err := persistWelcomeEndpoint(dir, identity, "http://panel.example.com:8443"); err == nil {
		t.Fatal("plain HTTP endpoint should be rejected")
	}
}
