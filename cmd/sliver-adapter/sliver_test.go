//go:build linux

package main

import (
	"testing"

	"github.com/bishopfox/sliver/protobuf/clientpb"
)

func TestBeaconTiming(t *testing.T) {
	tests := []struct {
		name         string
		intervalNS   int64
		jitterNS     int64
		wantSeconds  int64
		wantJitterPc int64
	}{
		{name: "no jitter", intervalNS: 5_000_000_000, wantSeconds: 5},
		{name: "thirty percent", intervalNS: 5_000_000_000, jitterNS: 1_500_000_000, wantSeconds: 5, wantJitterPc: 30},
		{name: "clamp to one hundred", intervalNS: 5_000_000_000, jitterNS: 9_000_000_000, wantSeconds: 5, wantJitterPc: 100},
		{name: "empty interval", jitterNS: 1_000_000_000},
		{name: "negative", intervalNS: -1, jitterNS: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			seconds, percent := beaconTiming(test.intervalNS, test.jitterNS)
			if seconds != test.wantSeconds || percent != test.wantJitterPc {
				t.Fatalf("beaconTiming() = (%d, %d), want (%d, %d)", seconds, percent, test.wantSeconds, test.wantJitterPc)
			}
		})
	}
}

func TestJobSnapshotMirrorsGetJobs(t *testing.T) {
	job := &clientpb.Job{
		ID:          7,
		Name:        "https-prod",
		Description: "company listener",
		Protocol:    "https",
		Port:        443,
		Domains:     []string{"c2.example.test"},
		ProfileName: "prod-profile",
	}
	got := jobSnapshot(job)
	if got.ExternalJobID != "7" || got.Name != "https-prod" || got.Protocol != "https" ||
		got.Port != 443 || got.ProfileName != "prod-profile" {
		t.Fatalf("jobSnapshot() = %+v", got)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "c2.example.test" {
		t.Fatalf("domains = %#v", got.Domains)
	}
	job.Domains[0] = "mutated"
	if got.Domains[0] != "c2.example.test" {
		t.Fatal("jobSnapshot aliases the Sliver job domains")
	}
}
