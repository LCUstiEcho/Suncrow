package db

import "testing"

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
