package enrich

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCollectRDAP(t *testing.T) {
	const body = `{
  "handle": "2336799_DOMAIN_COM-VRSN",
  "ldhName": "EXAMPLE.COM",
  "status": ["client delete prohibited"],
  "events": [
    {"eventAction": "registration", "eventDate": "1995-08-14T04:00:00Z"},
    {"eventAction": "expiration", "eventDate": "2025-08-13T04:00:00Z"}
  ],
  "nameservers": [{"ldhName": "A.IANA-SERVERS.NET."}],
  "entities": [{
    "handle": "376",
    "roles": ["registrar"],
    "vcardArray": ["vcard", [["fn", {}, "text", "RESERVED-Internet Assigned Numbers Authority"]]]
  }]
}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/domain/example.com" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/rdap+json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	e := &Engine{intelClient: srv.Client(), rdapBase: srv.URL}
	identities, err := e.collectRDAP("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(identities) != 2 {
		t.Fatalf("identities = %+v", identities)
	}
	if identities[0].Kind != "rdap" || identities[0].Value != "2336799_DOMAIN_COM-VRSN" {
		t.Fatalf("rdap identity = %+v", identities[0])
	}
	if identities[1].Kind != "whois" ||
		identities[1].Value != "RESERVED-Internet Assigned Numbers Authority" {
		t.Fatalf("whois identity = %+v", identities[1])
	}
	nameservers, _ := identities[0].Data["nameservers"].([]string)
	if len(nameservers) != 1 || nameservers[0] != "a.iana-servers.net" {
		t.Fatalf("nameservers = %+v", identities[0].Data["nameservers"])
	}
}

func TestCollectRDAPNotFoundIsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	e := &Engine{intelClient: srv.Client(), rdapBase: srv.URL}
	identities, err := e.collectRDAP("missing.example")
	if err != nil {
		t.Fatalf("404 should not be an error: %v", err)
	}
	if len(identities) != 0 {
		t.Fatalf("identities = %+v", identities)
	}
}

func TestCollectRDAPRateLimitIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	t.Cleanup(srv.Close)

	e := &Engine{intelClient: srv.Client(), rdapBase: srv.URL}
	identities, err := e.collectRDAP("example.com")
	if err == nil {
		t.Fatalf("429 should be retryable, got identities = %+v", identities)
	}
	if !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectRDAPCachesPerDomain(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/rdap+json")
		_, _ = w.Write([]byte(`{"handle":"X","ldhName":"EXAMPLE.COM"}`))
	}))
	t.Cleanup(srv.Close)

	e := &Engine{intelClient: srv.Client(), rdapBase: srv.URL}
	if _, err := e.collectRDAP("example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.collectRDAP("example.com"); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}
