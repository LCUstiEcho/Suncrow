package db

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestScreenshotIsGenericErrorPage(t *testing.T) {
	status := 404
	short := int64(180)
	if !screenshotIsGenericErrorPage(&ingest.Asset{StatusCode: &status, PageTitle: "404 Not Found", ContentLength: &short}) {
		t.Fatal("generic 404 should be rejected")
	}
	if screenshotIsGenericErrorPage(&ingest.Asset{StatusCode: &status, PageTitle: "Example Corp", ContentLength: &short}) {
		t.Fatal("branded page should be kept")
	}
	ok := 200
	if screenshotIsGenericErrorPage(&ingest.Asset{StatusCode: &ok, PageTitle: "404 Not Found"}) {
		t.Fatal("200 page should be kept")
	}
	empty := 403
	if !screenshotIsGenericErrorPage(&ingest.Asset{StatusCode: &empty, PageTitle: "", ContentLength: &short}) {
		t.Fatal("tiny empty 403 should be rejected")
	}
}
