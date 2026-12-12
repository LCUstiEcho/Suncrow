//go:build linux

package main

import "testing"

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
