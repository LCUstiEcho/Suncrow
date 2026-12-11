package db

import (
	"slices"
	"testing"
)

func TestWorkItemBatchSizeCapsScreenshotRuns(t *testing.T) {
	cases := []struct {
		name string
		cfg  stepConfig
		want int
	}{
		{"default", stepConfig{}, 50},
		{"explicit", stepConfig{BatchSize: 75}, 75},
		{"screenshot default", stepConfig{Engine: "httpx"}, 20},
		{"screenshot large", stepConfig{Engine: "httpx", BatchSize: 100}, 20},
		{"screenshot disabled", stepConfig{Engine: "httpx", BatchSize: 100, Params: map[string]any{"screenshot": false}}, 100},
		{"other engine", stepConfig{Engine: "nuclei", BatchSize: 100}, 100},
	}
	for _, tc := range cases {
		if got := workItemBatchSize(tc.cfg); got != tc.want {
			t.Errorf("%s: batch = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestSplitTargetsByIPVersion(t *testing.T) {
	v4, v6 := splitTargetsByIPVersion([]string{
		"example.com",
		"192.0.2.10",
		"2001:db8::1",
		"[2001:db8::2]",
		"10.0.0.0/8",
		"2001:db8::/64",
		" ",
	})
	if !slices.Equal(v4, []string{"example.com", "192.0.2.10", "10.0.0.0/8"}) {
		t.Fatalf("v4 = %v", v4)
	}
	if !slices.Equal(v6, []string{"2001:db8::1", "[2001:db8::2]", "2001:db8::/64"}) {
		t.Fatalf("v6 = %v", v6)
	}

	v4, v6 = splitTargetsByIPVersion([]string{"192.0.2.10", "192.0.2.11"})
	if len(v6) != 0 || len(v4) != 2 {
		t.Fatalf("pure v4 split = %v / %v", v4, v6)
	}
}
