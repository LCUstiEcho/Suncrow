package db

import (
	"strings"
	"testing"
	"time"
)

func TestMissingScopeReachability(t *testing.T) {
	now := time.Now()
	scope := AuthorizationScope{
		Domains: []string{"example.com"},
		CIDRs:   []string{"10.20.0.0/16"},
	}
	tests := []struct {
		name    string
		records []proxyReachabilityRow
		want    []string
	}{
		{
			name: "covered by domain and exact cidr",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "www.example.com", Port: 443, ResolvedIPs: []string{"10.20.1.5"}, LastVerified: now},
				{Kind: "cidr", Value: "10.20.0.0/16", LastVerified: now},
			},
		},
		{
			name: "domain resolves to public address",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "example.com", Port: 443, ResolvedIPs: []string{"93.184.216.34"}, LastVerified: now},
				{Kind: "cidr", Value: "10.20.0.0/16", LastVerified: now},
			},
		},
		{
			name: "narrower cidr probe does not cover the task cidr",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "example.com", Port: 443, ResolvedIPs: []string{"10.20.1.5"}, LastVerified: now},
				{Kind: "cidr", Value: "10.20.1.0/24", LastVerified: now},
			},
			want: []string{"cidr:10.20.0.0/16"},
		},
		{
			name: "broader cidr probe covers the task cidr",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "example.com", Port: 443, ResolvedIPs: []string{"10.20.1.5"}, LastVerified: now},
				{Kind: "cidr", Value: "10.0.0.0/8", LastVerified: now},
			},
		},
		{
			name: "domain probe with private address outside task cidrs is not enough",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "example.com", Port: 443, ResolvedIPs: []string{"192.168.1.10"}, LastVerified: now},
				{Kind: "cidr", Value: "10.20.0.0/16", LastVerified: now},
			},
			want: []string{"domain:example.com"},
		},
		{
			name: "domain outside suffix does not match",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "notexample.com", Port: 443, ResolvedIPs: []string{"93.184.216.34"}, LastVerified: now},
				{Kind: "cidr", Value: "10.20.0.0/16", LastVerified: now},
			},
			want: []string{"domain:example.com"},
		},
		{
			name: "domain probe without a resolved address is not evidence",
			records: []proxyReachabilityRow{
				{Kind: "domain", Value: "example.com", Port: 443, LastVerified: now},
				{Kind: "cidr", Value: "10.20.0.0/16", LastVerified: now},
			},
			want: []string{"domain:example.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := missingScopeReachability(scope, tt.records)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("missingScopeReachability() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMissingScopeReachabilityRejectsIPv6Mismatch(t *testing.T) {
	scope := AuthorizationScope{CIDRs: []string{"10.20.0.0/16"}}
	records := []proxyReachabilityRow{
		{Kind: "cidr", Value: "2001:db8::/32"},
	}
	got := missingScopeReachability(scope, records)
	if len(got) != 1 || got[0] != "cidr:10.20.0.0/16" {
		t.Fatalf("missingScopeReachability() = %v", got)
	}
}
