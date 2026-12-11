package cdn

import (
	"context"
	"errors"
	"testing"
)

func TestProviderForCNAME(t *testing.T) {
	cases := map[string]string{
		"app.example.com.cloudflare.net.": "Cloudflare",
		"x.akamaiedge.net":                "Akamai",
		"d123.cloudfront.net":             "Amazon CloudFront",
		"example.com":                     "",
		"notcloudflare.net":               "",
		"foo.b-cdn.net":                   "Bunny CDN",
	}
	for cname, want := range cases {
		if got := ProviderForCNAME(cname); got != want {
			t.Fatalf("ProviderForCNAME(%q) = %q, want %q", cname, got, want)
		}
	}
}

func TestDetectUsesCanonicalName(t *testing.T) {
	detector := Detector{Lookup: func(_ context.Context, host string) (string, error) {
		if host != "www.example.com" {
			t.Fatalf("host = %q", host)
		}
		return "edge.example.com.cdn.cloudflare.net.", nil
	}}
	result, err := detector.Detect(context.Background(), "WWW.Example.com.")
	if err != nil {
		t.Fatal(err)
	}
	if result.Host != "www.example.com" || result.Provider != "Cloudflare" ||
		result.CNAME != "edge.example.com.cdn.cloudflare.net" {
		t.Fatalf("result = %+v", result)
	}
}

func TestDetectNoCNAMEReturnsEmptyProvider(t *testing.T) {
	detector := Detector{Lookup: func(_ context.Context, host string) (string, error) {
		return host + ".", nil
	}}
	result, err := detector.Detect(context.Background(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if result.Provider != "" || result.CNAME != "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestDetectPropagatesLookupError(t *testing.T) {
	want := errors.New("dns down")
	detector := Detector{Lookup: func(context.Context, string) (string, error) { return "", want }}
	if _, err := detector.Detect(context.Background(), "example.com"); !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
}
