package collector

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testManifest(urlTemplate string) Manifest {
	return Manifest{
		Schema:  Schema,
		Slug:    "example-feed",
		Name:    "Example Feed",
		Version: "1.0.0",
		Egress: Egress{
			AllowHosts: []string{"127.0.0.1"},
			AllowHTTP:  true,
		},
		Action: Action{
			Type:        "http_json",
			Method:      http.MethodGet,
			URLTemplate: urlTemplate,
			ResultsPath: "data.items",
			FieldMap: map[string]string{
				"domain": "host",
				"ip":     "address",
				"url":    "link",
			},
		},
	}
}

func TestValidateAndFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "example.com" {
			t.Fatalf("q = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":{"items":[
			{"host":"a.example.com","address":"203.0.113.10","link":"https://a.example.com/"}
		]}}`))
	}))
	defer srv.Close()
	m := testManifest(srv.URL + "/search?q={target}")
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	rows, err := m.Fetch(context.Background(), "example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["domain"] != "a.example.com" ||
		rows[0]["ip"] != "203.0.113.10" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestFetchRejectsHostOutsideAllowlist(t *testing.T) {
	m := testManifest("https://evil.example.net/?q={target}")
	m.Egress.AllowHosts = []string{"api.example.com"}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Fetch(context.Background(), "example.com", nil); err == nil {
		t.Fatal("expected allowlist rejection")
	}
}

func TestFetchRejectsCrossHostRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, "https://evil.example.net/collect", http.StatusFound)
	}))
	defer srv.Close()
	m := testManifest(srv.URL + "/search?q={target}")
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Fetch(context.Background(), "example.com", nil); err == nil {
		t.Fatal("expected redirect allowlist rejection")
	}
}

func TestVerifySignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := testManifest("https://api.example.com/?q={target}")
	raw, err := m.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	key := base64.StdEncoding.EncodeToString(pub)
	if err := Verify(m, sig, key); err != nil {
		t.Fatal(err)
	}
	m.Version = "2.0.0"
	if err := Verify(m, sig, key); err == nil {
		t.Fatal("expected signature mismatch")
	}
}

func TestValidationRejectsSecretHeadersAndMissingIdentity(t *testing.T) {
	m := testManifest("https://api.example.com/?q={target}")
	m.Action.Headers = map[string]string{"Authorization": "secret"}
	if err := m.Validate(); err == nil {
		t.Fatal("expected secret header rejection")
	}
	m = testManifest("https://api.example.com/?q={target}")
	m.Action.FieldMap = map[string]string{"description": "summary"}
	if err := m.Validate(); err == nil {
		t.Fatal("expected identity field rejection")
	}
}
