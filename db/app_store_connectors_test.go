package db

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestAppStoreConnectorCRUDAndCredential(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	store := d.AppStoreConnectors()
	name := fmt.Sprintf("android-test-%d", time.Now().UnixNano())
	item, err := store.Save(0, AppStoreConnectorInput{
		Platform:  "android",
		Name:      name,
		BaseURL:   "https://partner.example.com/apps/search?term={term}&platform={platform}",
		APIKey:    "test-secret-key",
		Enabled:   true,
		Priority:  1000000,
		UpdatedBy: "tester",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Delete(item.ID) })
	if !item.Configured || !item.CredentialConfigured {
		t.Fatalf("connector not configured: %+v", item)
	}

	cred, err := store.Credential(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cred.APIKey != "test-secret-key" || cred.BaseURL != item.BaseURL {
		t.Fatalf("credential = %+v", cred)
	}
	picked, err := store.Pick("android")
	if err != nil {
		t.Fatal(err)
	}
	if picked.ID != item.ID {
		t.Fatalf("picked = %+v, want %d", picked, item.ID)
	}

	updated, err := store.Save(item.ID, AppStoreConnectorInput{
		Platform: "android",
		Name:     name,
		BaseURL:  "https://partner.example.com/v2/search",
		Enabled:  false,
		Priority: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.Priority != 5 || !updated.CredentialConfigured {
		t.Fatalf("updated = %+v", updated)
	}
	cred, err = store.Credential(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cred.APIKey != "test-secret-key" {
		t.Fatalf("empty API key update erased the credential: %+v", cred)
	}

	if err := store.SetTestResult(item.ID, true, "", map[string]any{"total": 1}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.LastTestOK || got.LastTestAt == nil {
		t.Fatalf("test result not persisted: %+v", got)
	}

	if err := store.Delete(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(item.ID); !errors.Is(err, ErrAppStoreConnectorNotFound) {
		t.Fatalf("after delete err = %v", err)
	}
}

func TestAppStoreConnectorValidation(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	store := d.AppStoreConnectors()
	if _, err := store.Save(0, AppStoreConnectorInput{
		Platform: "windows",
		BaseURL:  "https://example.com",
	}); !errors.Is(err, ErrAssetSourceValidation) {
		t.Fatalf("unsupported platform err = %v", err)
	}
	if _, err := store.Save(0, AppStoreConnectorInput{
		Platform: "android",
		BaseURL:  "ftp://example.com",
	}); !errors.Is(err, ErrAssetSourceValidation) {
		t.Fatalf("invalid URL err = %v", err)
	}
	if _, err := store.Save(0, AppStoreConnectorInput{
		Platform: "android",
		BaseURL:  "https://user:pass@example.com",
	}); !errors.Is(err, ErrAssetSourceValidation) {
		t.Fatalf("credential URL err = %v", err)
	}
}
