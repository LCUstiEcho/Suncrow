package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestScreenshotCompletionLaneRequiresReadableArtifact(t *testing.T) {
	id := int64(7)
	asset := &db.Asset{Type: "service", URL: "https://example.com", ScreenshotArtifactID: &id}

	lane := screenshotCompletionLane(asset, false)
	if lane.State != db.CompletionPending || lane.Reason != "screenshot_unavailable" {
		t.Fatalf("missing artifact lane = %+v", lane)
	}
	if lane := screenshotCompletionLane(asset, true); lane.State != db.CompletionDone {
		t.Fatalf("readable artifact lane = %+v, want done", lane)
	}
}

func TestHTTPCompletionLaneExplainsMissingTask(t *testing.T) {
	asset := &db.Asset{Type: "service", URL: "https://example.com"}
	lane := httpCompletionLane(asset, db.CompletionRow{})
	if lane.State != db.CompletionSkipped || lane.Reason != "no_task" {
		t.Fatalf("no-task lane = %+v", lane)
	}
}
