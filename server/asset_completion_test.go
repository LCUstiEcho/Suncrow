package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCompletionIdentitySubject(t *testing.T) {
	cases := []struct {
		item db.CompletionCandidate
		want string
	}{
		{db.CompletionCandidate{Type: "ip", IP: "203.0.113.9", Domain: "edge.example.com"}, "203.0.113.9"},
		{db.CompletionCandidate{Type: "subdomain", Domain: "api.example.com", RootDomain: "example.com", IP: "203.0.113.9"}, "example.com"},
		{db.CompletionCandidate{Type: "root_domain", Domain: "example.com", IP: "203.0.113.9"}, "example.com"},
		{db.CompletionCandidate{Type: "subdomain", Domain: "api.example.com"}, "api.example.com"},
	}
	for _, tc := range cases {
		if got := completionIdentitySubject(tc.item); got != tc.want {
			t.Fatalf("completionIdentitySubject(%+v) = %q, want %q", tc.item, got, tc.want)
		}
	}
}
