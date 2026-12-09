package enrich

import "testing"

func TestMurmur3Sum32KnownVectors(t *testing.T) {
	cases := []struct {
		in   string
		want int32
	}{
		{"", 0},
		{"foo", -156908512},
		{"hello", 613153351},
		{"http://example.com/favicon.ico", -2119253035},
	}
	for _, tc := range cases {
		if got := int32(murmur3Sum32([]byte(tc.in), 0)); got != tc.want {
			t.Errorf("murmur3(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestFaviconCandidatesUsesDeclaredIconOnly(t *testing.T) {
	body := []byte(`<html><head><link rel="shortcut icon" href="/static/fav.ico"></head></html>`)
	got := faviconCandidates("https://app.example.com/login", body)
	if len(got) != 1 || got[0] != "https://app.example.com/static/fav.ico" {
		t.Fatalf("candidates = %#v", got)
	}
}

func TestFaviconCandidatesSkipsNonHTTP(t *testing.T) {
	body := []byte(`<link rel="icon" href="javascript:alert(1)">`)
	if got := faviconCandidates("https://app.example.com/", body); len(got) != 0 {
		t.Fatalf("candidates = %#v", got)
	}
}
