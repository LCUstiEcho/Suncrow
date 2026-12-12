package db

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/collector"
)

func TestCollectionPluginCredentialsAreSealed(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	manifest := collector.Manifest{
		Schema:  collector.Schema,
		Slug:    fmt.Sprintf("credential-test-%d", time.Now().UnixNano()),
		Name:    "Credential test",
		Version: "1.0.0",
		Egress: collector.Egress{
			AllowHosts: []string{"api.example.com"},
		},
		Action: collector.Action{
			Type:        "http_json",
			Method:      http.MethodGet,
			URLTemplate: "https://api.example.com/?q={target}",
			CredentialHeaders: []collector.CredentialHeader{
				{Header: "Authorization", Secret: "token", Prefix: "Bearer "},
			},
			FieldMap: map[string]string{"domain": "host"},
		},
	}
	store := d.Scans()
	plugin, err := store.ImportCollectionPlugin(manifest, "", "", true, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_collection_plugins WHERE id=$1`, plugin.ID)
	})

	credential, err := store.SetCollectionPluginCredentials(plugin.ID, map[string]string{
		"token": "super-secret-token",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(credential.Fields) != 1 || credential.Fields[0] != "token" {
		t.Fatalf("fields = %#v", credential.Fields)
	}
	var raw string
	if err := d.QueryRow(`SELECT secret::text FROM scan_collection_plugin_credentials WHERE plugin_id=$1`, plugin.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "super-secret-token") || !strings.Contains(raw, sealedJSONKey) {
		t.Fatalf("raw credential is not sealed: %q", raw)
	}
	values, err := store.revealCollectionPluginCredentials(plugin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if values["token"] != "super-secret-token" {
		t.Fatalf("revealed token = %q", values["token"])
	}
	t.Setenv(secretKeyEnv, base64.StdEncoding.EncodeToString(testSecretKey))
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatalf("InitSecrets with credential row: %v", err)
	}
}

func TestCollectionPluginManifestIsRevalidatedBeforeRun(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := fmt.Sprintf("credential-test-key-%d", time.Now().UnixNano())
	store := d.Scans()
	if _, err := store.RegisterCollectionPluginKey(keyID, "test", base64.StdEncoding.EncodeToString(pub), "test"); err != nil {
		t.Fatal(err)
	}
	manifest := collector.Manifest{
		Schema:  collector.Schema,
		Slug:    fmt.Sprintf("signature-test-%d", time.Now().UnixNano()),
		Name:    "Signature test",
		Version: "1.0.0",
		Egress: collector.Egress{
			AllowHosts: []string{"api.example.com"},
		},
		Action: collector.Action{
			Type:        "http_json",
			Method:      http.MethodGet,
			URLTemplate: "https://api.example.com/?q={target}",
			FieldMap:    map[string]string{"domain": "host"},
		},
	}
	raw, err := manifest.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	plugin, err := store.ImportCollectionPlugin(manifest, signature, keyID, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_keys WHERE key_id=$1`, keyID)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugins WHERE id=$1`, plugin.ID)
	})

	tampered := manifest
	tampered.Version = "2.0.0"
	tamperedRaw, err := json.Marshal(tampered)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE scan_collection_plugins SET manifest=$2::jsonb WHERE id=$1`, plugin.ID, tamperedRaw); err != nil {
		t.Fatal(err)
	}
	stored, err := store.getCollectionPlugin(plugin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.verifyStoredCollectionPlugin(stored, tampered); !errors.Is(err, ErrCollectionPluginInvalid) {
		t.Fatalf("digest mismatch error = %v", err)
	}
	digest, err := tampered.SHA256()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE scan_collection_plugins SET manifest_sha256=$2 WHERE id=$1`, plugin.ID, digest); err != nil {
		t.Fatal(err)
	}
	stored, err = store.getCollectionPlugin(plugin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.verifyStoredCollectionPlugin(stored, tampered); !errors.Is(err, collector.ErrInvalidSignature) {
		t.Fatalf("signature mismatch error = %v", err)
	}
}
