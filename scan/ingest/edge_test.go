package ingest

import (
	"slices"
	"strings"
	"testing"
)

func TestParseHttpxEdgeEvidence(t *testing.T) {
	res, err := Parse("httpx-jsonl", strings.NewReader(`{"url":"https://app.example.com/","status_code":403,"title":"Just a moment...","tech":["Cloudflare"],"webserver":"cloudflare","header":{"cf_ray":"abc123-HKG","cf_mitigated":"challenge","server":"cloudflare"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assets) != 1 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	asset := res.Assets[0]
	if asset.CDNName != "Cloudflare" || asset.EdgeEvidence == nil ||
		!asset.EdgeEvidence.Challenge || !asset.EdgeEvidence.AnycastLikely {
		t.Fatalf("asset = %+v evidence = %+v", asset, asset.EdgeEvidence)
	}
	for _, tag := range []string{"edge:cloudflare", "waf", "waf:cloudflare", "waf-challenge", "anycast-likely"} {
		if !slices.Contains(asset.Tags, tag) {
			t.Fatalf("tags = %v, missing %s", asset.Tags, tag)
		}
	}
}

func TestParseFingerprintxEdgeEvidence(t *testing.T) {
	res, err := Parse("fingerprintx-jsonl", strings.NewReader(`{"host":"app.example.com","ip":"198.51.100.10","port":443,"protocol":"https","tls":true,"transport":"tcp","version":"AmazonS3","metadata":{"status":"403 Forbidden","statusCode":403,"responseHeaders":{"Server":["CloudFront"],"X-Amz-Cf-Pop":["HKG60"],"X-Amzn-Waf-Action":["challenge"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v", res.Assets)
	}
	service := res.Assets[0]
	if service.CDNName != "Amazon CloudFront" || service.EdgeEvidence == nil {
		t.Fatalf("service = %+v", service)
	}
	if service.EdgeEvidence.WAFProvider != "AWS WAF" || !service.EdgeEvidence.Challenge {
		t.Fatalf("evidence = %+v", service.EdgeEvidence)
	}
	for _, tag := range []string{"edge:amazon-cloudfront", "waf:aws-waf", "waf-challenge", "anycast-likely"} {
		if !slices.Contains(service.Tags, tag) {
			t.Fatalf("tags = %v, missing %s", service.Tags, tag)
		}
	}
}
