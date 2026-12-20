package server

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestExpandDeclaredSignalTargetsExcludesAuto(t *testing.T) {
	s := &Server{}
	got := s.expandDeclaredSignalTargets(
		[]db.ScopeEgress{{Kind: "domain", Value: "Example.COM"}},
		[]db.TaskScope{
			{Kind: "subdomain", Domain: "api.example.com", Source: "manual", ApprovedByOperator: true},
			{Kind: "subdomain", Domain: "auto.example.com", Source: "auto"},
			{Kind: "ip", Net: "10.0.0.5", Source: "auto", ApprovedByOperator: true},
			{Kind: "subdomain", Domain: "agent.example.com", Source: "agent"},
			{Kind: "subdomain", Domain: "unapproved-manual.example.org", Source: "manual"},
			{Kind: "cidr", Net: "192.168.50.0/24", Source: "agent"},
		},
	)
	if len(got) != 2 {
		t.Fatalf("targets = %+v, want example.com (subdomains) and 10.0.0.5", got)
	}
	if got[0].Host != "example.com" || !got[0].IncludeSubdomains {
		t.Fatalf("first target = %+v", got[0])
	}
	if got[1].Host != "10.0.0.5" {
		t.Fatalf("approved auto row should count as an explicit IP, got %+v", got[1])
	}
	for _, tgt := range got {
		if tgt.Host == "agent.example.com" || tgt.Host == "unapproved-manual.example.org" || strings.HasPrefix(tgt.Host, "192.168.50.") {
			t.Fatalf("unapproved scope row leaked into passive signal targets: %+v", got)
		}
	}
}
