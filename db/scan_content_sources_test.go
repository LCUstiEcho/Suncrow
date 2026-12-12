package db

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanContentSourceLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	suffix := time.Now().UnixNano()
	source, err := store.CreateScanContentSource(
		fmt.Sprintf("content-source-%d", suffix),
		fmt.Sprintf("https://content.example.test/%d/index.json", suffix),
		base64.StdEncoding.EncodeToString(pub), false, true, "tester")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content_sources WHERE id=$1`, source.ID) })
	if source.Enabled != true || source.EntryCount != 0 {
		t.Fatalf("created source = %+v", source)
	}

	entry := ScanContentSourceEntry{
		SourceID: source.ID, Slug: "test-pack", Name: "Test pack", Kind: "wordlist",
		Version: "1", PackageURL: "https://content.example.test/test-pack.zip",
		PackageSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		SizeBytes:     42, License: "MIT", Status: "imported",
		ContentCreated: 3,
	}
	if err := store.RecordScanContentSourceEntry(entry); err != nil {
		t.Fatal(err)
	}
	if err := store.TouchScanContentSourceSync(source.ID, ""); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetScanContentSource(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EntryCount != 1 || got.ImportedCount != 1 || got.LastSyncedAt == nil {
		t.Fatalf("synced source = %+v", got)
	}
	entries, err := store.ListScanContentSourceEntries(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Slug != "test-pack" || entries[0].ContentCreated != 3 {
		t.Fatalf("entries = %+v", entries)
	}

	updated, err := store.UpdateScanContentSource(source.ID, source.Name+" updated",
		source.IndexURL, source.PublicKey, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled {
		t.Fatal("source remained enabled after update")
	}
	if err := store.DeleteScanContentSource(source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetScanContentSource(source.ID); !errors.Is(err, ErrContentSourceMissing) {
		t.Fatalf("deleted source error = %v", err)
	}
	if err := scan.ValidateContentSourceURL("http://content.example.test/index.json", false); err == nil {
		t.Fatal("HTTP URL accepted without allow_http")
	}
}
