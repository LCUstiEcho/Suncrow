package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func writeTestSliverOperatorFile(t *testing.T, endpointHost string, endpointPort int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "default-provider.json")
	payload := map[string]any{
		"operator":        "suncrow-default",
		"lhost":           endpointHost,
		"lport":           endpointPort,
		"token":           "operator-token",
		"certificate":     "-----BEGIN CERTIFICATE-----\nCLIENT\n-----END CERTIFICATE-----\n",
		"private_key":     "-----BEGIN PRIVATE KEY-----\nKEY\n-----END PRIVATE KEY-----\n",
		"ca_certificate":  "-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n",
		"unsupported_key": "ignored",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadDefaultC2ProviderSeed(t *testing.T) {
	path := writeTestSliverOperatorFile(t, "sliver-server", 31337)
	seed, err := loadDefaultC2ProviderSeed(path, "")
	if err != nil {
		t.Fatalf("loadDefaultC2ProviderSeed: %v", err)
	}
	if seed.Endpoint != "grpc+tls://sliver-server:31337" {
		t.Fatalf("endpoint = %q", seed.Endpoint)
	}
	var cred db.C2Credential
	if err := json.Unmarshal(seed.Credential, &cred); err != nil {
		t.Fatalf("credential JSON: %v", err)
	}
	if cred.Token != "operator-token" || cred.Cert == "" || cred.Key == "" || cred.CA == "" {
		t.Fatalf("credential = %+v", cred)
	}

	override, err := loadDefaultC2ProviderSeed(path, "grpc+tls://custom-host:4444")
	if err != nil {
		t.Fatalf("load with endpoint override: %v", err)
	}
	if override.Endpoint != "grpc+tls://custom-host:4444" {
		t.Fatalf("override endpoint = %q", override.Endpoint)
	}

	if _, err := loadDefaultC2ProviderSeed(filepath.Join(t.TempDir(), "missing.json"), ""); !os.IsNotExist(err) {
		t.Fatalf("missing file error = %v, want not-exist", err)
	}

	badTokenPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badTokenPath, []byte(`{"lhost":"sliver-server","lport":31337}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDefaultC2ProviderSeed(badTokenPath, ""); err == nil {
		t.Fatal("seed without credentials was accepted")
	}
}

func TestDefaultC2ProviderBootstrapCreatesIdempotently(t *testing.T) {
	h := newScanAPIHarness(t)
	f := newAccessToolFixture(t, h, "", false)
	path := writeTestSliverOperatorFile(t, "sliver-server", 31337)
	t.Setenv("SUNCROW_C2_DEFAULT_PROVIDER_FILE", path)
	t.Setenv("SUNCROW_C2_DEFAULT_PROVIDER_NAME", "Local Sliver Test")
	t.Setenv("SUNCROW_C2_DEFAULT_COMPANY_ID", strconv.FormatInt(f.companyID, 10))
	t.Setenv("SUNCROW_C2_DEFAULT_PROVIDER_ENDPOINT", "")

	ctx := context.Background()
	done, err := h.s.bootstrapDefaultC2Provider(ctx)
	if err != nil || !done {
		t.Fatalf("bootstrapDefaultC2Provider() = (%v, %v), want (true, nil)", done, err)
	}
	provider, err := findC2ProviderByName(ctx, h.s.m.pg, f.companyID, "Local Sliver Test")
	if err != nil {
		t.Fatal(err)
	}
	if provider == nil {
		t.Fatal("default provider was not created")
	}
	if provider.CreatedBy != defaultC2ProviderActor || provider.Endpoint != "grpc+tls://sliver-server:31337" ||
		provider.TLSMode != "verify" || provider.Status != "unknown" || !provider.CredentialSet {
		t.Fatalf("created provider = %+v", provider)
	}
	cred, err := h.s.m.pg.C2ProviderCredential(ctx, provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Token != "operator-token" {
		t.Fatalf("stored token mismatch: %q", cred.Token)
	}

	// A second attempt must not create a duplicate or overwrite edits.
	done, err = h.s.bootstrapDefaultC2Provider(ctx)
	if err != nil || !done {
		t.Fatalf("second bootstrap() = (%v, %v), want (true, nil)", done, err)
	}
	list, err := h.s.m.pg.ListC2Providers(ctx, db.C2ProviderFilter{CompanyID: f.companyID})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range list {
		if item.Name == "Local Sliver Test" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("default provider count = %d, want 1", count)
	}

	// Disabling the provider is an operator decision; bootstrap must not undo it.
	if _, err := h.s.m.pg.DisableC2Provider(ctx, provider.ID); err != nil {
		t.Fatal(err)
	}
	done, err = h.s.bootstrapDefaultC2Provider(ctx)
	if err != nil || !done {
		t.Fatalf("bootstrap after disable() = (%v, %v), want (true, nil)", done, err)
	}
	updated, err := h.s.m.pg.GetC2Provider(ctx, provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "disabled" {
		t.Fatalf("provider status after bootstrap = %q, want disabled", updated.Status)
	}
}

func TestDefaultC2ProviderBootstrapWaitsForSeedAndCompany(t *testing.T) {
	h := newScanAPIHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Setenv("SUNCROW_C2_DEFAULT_PROVIDER_FILE", filepath.Join(t.TempDir(), "not-ready.json"))
	done, err := h.s.bootstrapDefaultC2Provider(ctx)
	if err != nil || done {
		t.Fatalf("missing seed = (%v, %v), want (false, nil)", done, err)
	}

	path := writeTestSliverOperatorFile(t, "sliver-server", 31337)
	t.Setenv("SUNCROW_C2_DEFAULT_PROVIDER_FILE", path)
	t.Setenv("SUNCROW_C2_DEFAULT_COMPANY_ID", "9223372036854775807")
	done, err = h.s.bootstrapDefaultC2Provider(ctx)
	if err != nil || done {
		t.Fatalf("missing company = (%v, %v), want (false, nil)", done, err)
	}
}
