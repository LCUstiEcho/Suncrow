package enrich

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestResolveDoHCollectsAAndAAAA(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("name"); got != "www.example.com" {
			t.Errorf("name = %q", got)
		}
		w.Header().Set("Content-Type", "application/dns-json")
		switch r.URL.Query().Get("type") {
		case "A":
			fmt.Fprint(w, `{"Status":0,"Answer":[
				{"name":"www.example.com.","type":5,"data":"edge.example.net."},
				{"name":"edge.example.net.","type":1,"data":"203.0.113.50"},
				{"name":"edge.example.net.","type":1,"data":"198.18.0.9"}
			]}`)
		case "AAAA":
			fmt.Fprint(w, `{"Status":0,"Answer":[{"name":"www.example.com.","type":28,"data":"2001:db8::50"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	e := &Engine{intelClient: srv.Client(), dohBase: srv.URL}
	got := e.resolveDoH("www.example.com")
	if len(got) != 2 || got[0] != "203.0.113.50" || got[1] != "2001:db8::50" {
		t.Fatalf("resolveDoH = %#v", got)
	}
}

func TestFilterFakeResolverData(t *testing.T) {
	ips, removed := filterFakeIPs([]string{"198.18.0.4", "203.0.113.9"})
	if removed != 1 || len(ips) != 1 || ips[0] != "203.0.113.9" {
		t.Fatalf("filterFakeIPs = %#v removed=%d", ips, removed)
	}
	records, removed := filterFakeDNSRecords([]db.AssetDNSRecord{
		{RecordType: "A", Value: "198.19.0.3"},
		{RecordType: "A", Value: "203.0.113.9"},
		{RecordType: "NS", Value: "ns1.example.net"},
	})
	if removed != 1 || len(records) != 2 {
		t.Fatalf("filterFakeDNSRecords = %#v removed=%d", records, removed)
	}
}
