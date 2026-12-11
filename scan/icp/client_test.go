package icp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLookupParsesNestedProviderResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("domain"); got != "example.com" {
			t.Fatalf("domain = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"domain":"example.com","icp":"京ICP备12345678号-1","unitName":"Example Technology Co."}}`))
	}))
	defer srv.Close()

	rec, err := (Client{Endpoint: srv.URL + "/lookup", APIKey: "test-key"}).Lookup(context.Background(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ICP != "京ICP备12345678号-1" || rec.Company != "Example Technology Co." {
		t.Fatalf("unexpected record: %+v", rec)
	}
}

func TestLookupTemplateAndNoRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/icp/example.com" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":{"icp":""}}`))
	}))
	defer srv.Close()

	if _, err := (Client{Endpoint: srv.URL + "/icp/{domain}"}).Lookup(context.Background(), "example.com"); err != ErrNoRecord {
		t.Fatalf("err = %v", err)
	}
}
