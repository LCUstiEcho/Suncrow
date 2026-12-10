package enrich

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCollectCertificateTransparency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("domain"); got != "example.com" {
			t.Fatalf("domain = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{"id":"101","dns_names":["*.example.com","example.com","www.example.com"],
			 "not_before":"2026-01-02T00:00:00Z","not_after":"2026-04-02T00:00:00Z","revoked":false},
			{"id":"102","dns_names":["api.example.com"],
			 "not_before":"2026-02-02T00:00:00Z","not_after":"2026-05-02T00:00:00Z","revoked":false}
		]`)
	}))
	defer srv.Close()

	e := &Engine{intelClient: srv.Client(), ctBase: srv.URL}
	hosts, err := e.collectCertificateTransparency("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].Host != "api.example.com" || hosts[1].Host != "www.example.com" {
		t.Fatalf("hosts = %+v", hosts)
	}
	if hosts[0].SourceKind != "ct" || hosts[0].ExternalID != "102" {
		t.Fatalf("ct provenance = %+v", hosts[0])
	}
}

func TestCollectPassiveDNSGroupsAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "example.com" {
			t.Fatalf("q = %q", got)
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "www.example.com,192.0.2.1\nwww.example.com,192.0.2.2\napi.example.com,2001:db8::1\n")
	}))
	defer srv.Close()

	e := &Engine{intelClient: srv.Client(), pdnsBase: srv.URL}
	hosts, err := e.collectPassiveDNS("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Fatalf("hosts = %+v", hosts)
	}
	if hosts[0].Host != "api.example.com" || hosts[0].RecordType != "AAAA" {
		t.Fatalf("api host = %+v", hosts[0])
	}
	if hosts[1].Host != "www.example.com" || len(hosts[1].RecordValues) != 2 {
		t.Fatalf("www host = %+v", hosts[1])
	}
}

func TestDiscoverySubdomainRejectsRootAndWildcardOnly(t *testing.T) {
	for _, raw := range []string{"example.com", "*.example.com", "evil-example.com", ""} {
		if got := discoverySubdomain(raw, "example.com"); got != "" {
			t.Fatalf("discoverySubdomain(%q) = %q", raw, got)
		}
	}
	if got := discoverySubdomain("*.api.example.com.", "example.com"); got != "api.example.com" {
		t.Fatalf("wildcard host = %q", got)
	}
}
