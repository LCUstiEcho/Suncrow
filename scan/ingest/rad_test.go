package ingest

import (
	"strings"
	"testing"
)

func TestReadRadText(t *testing.T) {
	res, err := Parse("rad-text", strings.NewReader(`
GET https://user:pass@app.example.com/admin?x=1
POST https://app.example.com/api/login
https://app.example.com/static/app.js
https://app.example.com/admin?x=1
ftp://app.example.com/files
`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 3 || len(res.Assets) != 3 {
		t.Fatalf("events=%d assets=%+v", res.Events, res.Assets)
	}
	if res.Skipped != 2 {
		t.Fatalf("skipped=%d, want duplicate and non-http URL skipped", res.Skipped)
	}
	if res.Assets[0].URL != "https://app.example.com/admin?x=1" {
		t.Fatalf("userinfo not stripped: %q", res.Assets[0].URL)
	}
	if !res.URLs()["https://app.example.com/static/app.js"] {
		t.Fatalf("bare URL line was not parsed: %v", res.URLs())
	}
	if !strings.Contains(res.Facts[1].Detail, "POST") {
		t.Fatalf("method missing from facts: %+v", res.Facts)
	}
}
