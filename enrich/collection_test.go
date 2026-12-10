package enrich

import (
	"net"
	"testing"

	"github.com/miekg/dns"
)

func TestDNSRecordValue(t *testing.T) {
	a := &dns.A{Hdr: dns.RR_Header{Name: "www.example.com.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("192.0.2.1")}
	if gotType, got := dnsRecordValue(a); gotType != "A" || got != "192.0.2.1" {
		t.Fatalf("A = %q %q", gotType, got)
	}
	cname := &dns.CNAME{Hdr: dns.RR_Header{Name: "www.example.com.", Rrtype: dns.TypeCNAME}, Target: "edge.example.net."}
	if gotType, got := dnsRecordValue(cname); gotType != "CNAME" || got != "edge.example.net" {
		t.Fatalf("CNAME = %q %q", gotType, got)
	}
	mx := &dns.MX{Hdr: dns.RR_Header{Name: "example.com.", Rrtype: dns.TypeMX}, Preference: 10, Mx: "mail.example.com."}
	if gotType, got := dnsRecordValue(mx); gotType != "MX" || got != "10 mail.example.com" {
		t.Fatalf("MX = %q %q", gotType, got)
	}
	txt := &dns.TXT{Hdr: dns.RR_Header{Name: "example.com.", Rrtype: dns.TypeTXT}, Txt: []string{"v=spf1 ", "-all"}}
	if gotType, got := dnsRecordValue(txt); gotType != "TXT" || got != "v=spf1 -all" {
		t.Fatalf("TXT = %q %q", gotType, got)
	}
}

func TestCymruFields(t *testing.T) {
	fields := firstCymruFields([]string{`"64500 | 192.0.2.0/24 | US | arin | 2026-01-01"`})
	if len(fields) < 5 || fields[0] != "64500" || fields[1] != "192.0.2.0/24" || fields[2] != "US" {
		t.Fatalf("fields = %+v", fields)
	}
}

func TestASNOriginName(t *testing.T) {
	if got := asnOriginName(net.ParseIP("192.0.2.10")); got != "10.2.0.192.origin.asn.cymru.com" {
		t.Fatalf("ipv4 = %q", got)
	}
	if got := asnOriginName(net.ParseIP("2001:db8::1")); got == "" || got[len(got)-len(".origin6.asn.cymru.com"):] != ".origin6.asn.cymru.com" {
		t.Fatalf("ipv6 = %q", got)
	}
}

func TestResolveRedirect(t *testing.T) {
	if got := resolveRedirect("https://a.example.com/path", "/login"); got != "https://a.example.com/login" {
		t.Fatalf("relative = %q", got)
	}
	if got := resolveRedirect("https://a.example.com/", "https://b.example.com/x"); got != "https://b.example.com/x" {
		t.Fatalf("absolute = %q", got)
	}
}
