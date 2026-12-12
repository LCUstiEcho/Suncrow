package db

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/collector"
)

func TestCollectionPluginRegistryReviewInstallAndRevocation(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := fmt.Sprintf("registry-test-%d", time.Now().UnixNano())
	slug := fmt.Sprintf("registry-test-%d", time.Now().UnixNano())
	store := d.Scans()
	if _, err := store.RegisterCollectionPluginKey(keyID, "registry test", base64.StdEncoding.EncodeToString(pub), "test"); err != nil {
		t.Fatal(err)
	}
	var sourceID int64
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_audit WHERE slug=$1 OR source_id=$2`, slug, sourceID)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_revocations WHERE slug=$1`, slug)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugins WHERE slug=$1`, slug)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_catalog WHERE slug=$1`, slug)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_sources WHERE id=$1`, sourceID)
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_keys WHERE key_id=$1`, keyID)
	})

	manifest := func(version string) collector.Manifest {
		return collector.Manifest{
			Schema:  collector.Schema,
			Slug:    slug,
			Name:    "Registry test",
			Version: version,
			Egress: collector.Egress{
				AllowHosts:           []string{"api.example.com"},
				MaxRequestsPerMinute: 60,
			},
			Action: collector.Action{
				Type:        "http_json",
				Method:      http.MethodGet,
				URLTemplate: "https://api.example.com/?q={target}",
				FieldMap:    map[string]string{"domain": "host"},
			},
		}
	}
	signManifest := func(m collector.Manifest) string {
		raw, err := m.CanonicalJSON()
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	}
	digest := func(m collector.Manifest) string {
		value, err := m.SHA256()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	m1, m2 := manifest("1.0.0"), manifest("2.0.0")
	doc := collector.IndexDocument{
		Schema: collector.IndexSchema,
		Name:   "Registry test index",
		Entries: []collector.IndexEntry{
			{Manifest: m1, Signature: signManifest(m1), KeyID: keyID},
			{Manifest: m2, Signature: signManifest(m2), KeyID: keyID},
		},
	}
	doc.Normalize()
	indexRaw, err := doc.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	doc.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, indexRaw))
	doc.KeyID = keyID
	indexBody, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}

	revocations := collector.RevocationDocument{
		Schema: collector.RevocationSchema,
		Revocations: []collector.Revocation{{
			Slug:           slug,
			Version:        m2.Version,
			ManifestSHA256: digest(m2),
			Reason:         "registry test revocation",
			Severity:       "high",
		}},
		KeyID: keyID,
	}
	revocations.Normalize()
	revocationRaw, err := revocations.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	revocations.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, revocationRaw))
	revocationBody, err := json.Marshal(revocations)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			_, _ = w.Write(indexBody)
		case "/revocations.json":
			_, _ = w.Write(revocationBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Setenv("SUNCROW_COLLECTOR_REGISTRY_ALLOW_LOCAL", "1")
	source, err := store.CreateCollectionPluginSource("registry-test-"+keyID,
		server.URL+"/index.json", server.URL+"/revocations.json", true, false, true, true, 0, "test")
	if err != nil {
		t.Fatal(err)
	}
	sourceID = source.ID

	summary, err := store.SyncCollectionPluginSource(t.Context(), source.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if !summary.EnvelopeOK || summary.Pending != 2 || summary.Added != 2 {
		t.Fatalf("unexpected sync summary: %+v", summary)
	}
	catalog, err := store.ListCollectionPluginCatalog(source.ID, "pending")
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 2 {
		t.Fatalf("pending catalog entries=%d, want 2", len(catalog))
	}

	entryByVersion := map[string]int64{}
	for _, entry := range catalog {
		entryByVersion[entry.Version] = entry.ID
	}
	if _, err := store.ReviewCollectionPluginCatalogEntry(t.Context(), entryByVersion[m1.Version], true, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	first, err := store.InstallCollectionPluginCatalogEntry(t.Context(), entryByVersion[m1.Version], true, "installer")
	if err != nil {
		t.Fatal(err)
	}
	if !first.Enabled {
		t.Fatal("first installed version is not enabled")
	}

	if _, err := store.ReviewCollectionPluginCatalogEntry(t.Context(), entryByVersion[m2.Version], true, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	second, err := store.InstallCollectionPluginCatalogEntry(t.Context(), entryByVersion[m2.Version], true, "installer")
	if err != nil {
		t.Fatal(err)
	}
	if !second.Enabled {
		t.Fatal("second installed version is not enabled")
	}
	firstAgain, err := store.getCollectionPlugin(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if firstAgain.Enabled {
		t.Fatal("enabling a new version must disable the previous version of the same slug")
	}

	revocationSummary, err := store.SyncCollectionPluginRevocations(t.Context(), source.ID, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if revocationSummary.Disabled != 1 {
		t.Fatalf("disabled=%d, want 1", revocationSummary.Disabled)
	}
	secondAgain, err := store.getCollectionPlugin(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if secondAgain.Enabled || secondAgain.RevokedAt == nil {
		t.Fatalf("registry-revoked plugin enabled=%v revoked_at=%v", secondAgain.Enabled, secondAgain.RevokedAt)
	}
	if _, err := store.RunCollectionPlugin(context.Background(), second.ID, 0, []string{"example.com"}, true, "test"); !errors.Is(err, ErrCollectionPluginRevoked) {
		t.Fatalf("run revoked plugin error=%v, want ErrCollectionPluginRevoked", err)
	}

	revocation, disabled, err := store.RevokeCollectionPlugin(t.Context(), slug, m1.Version, "", "local test revocation", "critical", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if revocation.ID == 0 || disabled != 1 {
		t.Fatalf("revocation=%+v disabled=%d", revocation, disabled)
	}
	firstAgain, err = store.getCollectionPlugin(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if firstAgain.Enabled || firstAgain.RevokedAt == nil {
		t.Fatalf("locally revoked plugin enabled=%v revoked_at=%v", firstAgain.Enabled, firstAgain.RevokedAt)
	}

	scheduled, err := store.SyncScheduledCollectionPluginSource(t.Context(), source.ID, "scheduler")
	if err != nil {
		t.Fatal(err)
	}
	if scheduled.Index == nil || scheduled.Index.Entries != 2 {
		t.Fatalf("scheduled index summary=%+v", scheduled.Index)
	}
	if scheduled.Revocations == nil || scheduled.Revocations.Revocations != 1 {
		t.Fatalf("scheduled revocation summary=%+v", scheduled.Revocations)
	}
	sourceAfter, err := store.getCollectionPluginSource(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sourceAfter.LastStatus != "success" || sourceAfter.LastAttemptAt == nil {
		t.Fatalf("scheduled source status=%q attempted=%v", sourceAfter.LastStatus, sourceAfter.LastAttemptAt)
	}
}

func TestCollectionPluginSourceScheduleClaim(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	store := d.Scans()
	source, err := store.CreateCollectionPluginSource(
		fmt.Sprintf("scheduled-registry-%d", time.Now().UnixNano()),
		fmt.Sprintf("https://registry.example.com/index.json?test=%d", time.Now().UnixNano()),
		"", true, false, false, true, 60, "test",
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_collection_plugin_sources WHERE id=$1`, source.ID)
	})
	if source.NextSyncAt == nil || !source.NextSyncAt.After(time.Now()) {
		t.Fatalf("next_sync_at=%v, want a future schedule", source.NextSyncAt)
	}

	if _, err := d.Exec(`UPDATE scan_collection_plugin_sources SET next_sync_at=now()-interval '1 minute' WHERE id=$1`, source.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimDueCollectionPluginSources(time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var selected *CollectionPluginSource
	for i := range claimed {
		if claimed[i].ID == source.ID {
			selected = &claimed[i]
			break
		}
	}
	if selected == nil {
		t.Fatalf("claimed=%+v, want source %d", claimed, source.ID)
	}
	if selected.NextSyncAt == nil || !selected.NextSyncAt.After(time.Now()) {
		t.Fatalf("claimed next_sync_at=%v, want a future schedule", selected.NextSyncAt)
	}
	if selected.LastAttemptAt == nil {
		t.Fatal("claimed source must record last_attempt_at")
	}
	again, err := store.ClaimDueCollectionPluginSources(time.Now().Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range again {
		if item.ID == source.ID {
			t.Fatalf("claimed the same source again: %+v", item)
		}
	}

	updated, err := store.UpdateCollectionPluginSource(source.ID, source.Name, source.IndexURL, "",
		true, false, false, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.NextSyncAt != nil || updated.SyncIntervalMinutes != 0 {
		t.Fatalf("manual-only source next_sync_at=%v interval=%d", updated.NextSyncAt, updated.SyncIntervalMinutes)
	}
}
