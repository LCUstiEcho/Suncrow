package edge

import (
	"slices"
	"testing"
)

func TestInspectCloudflareChallenge(t *testing.T) {
	ev := Inspect(map[string][]string{
		"Server":          {"cloudflare"},
		"CF-Ray":          {"abc123-HKG"},
		"CF-Mitigated":    {"challenge"},
		"CF-Cache-Status": {"DYNAMIC"},
	}, []string{"Cloudflare"}, "Just a moment...", 403)
	if ev.Provider != "Cloudflare" || ev.WAFProvider != "Cloudflare" ||
		!ev.Challenge || !ev.AnycastLikely {
		t.Fatalf("evidence = %+v", ev)
	}
	if ev.ChallengeKind != "Cloudflare managed challenge" {
		t.Fatalf("challenge kind = %q", ev.ChallengeKind)
	}
	for _, tag := range []string{"edge:cloudflare", "waf", "waf:cloudflare", "waf-challenge", "anycast-likely"} {
		if !slices.Contains(ev.Tags(), tag) {
			t.Fatalf("tags = %v, missing %s", ev.Tags(), tag)
		}
	}
}

func TestInspectCloudFrontWithAWSWAFChallenge(t *testing.T) {
	ev := Inspect(map[string][]string{
		"X-Amz-Cf-Pop":      {"HKG60"},
		"X-Amz-Cf-Id":       {"request-id"},
		"X-Amzn-Waf-Action": {"challenge"},
	}, nil, "", 403)
	if ev.Provider != "Amazon CloudFront" || ev.WAFProvider != "AWS WAF" ||
		!ev.Challenge || !ev.AnycastLikely {
		t.Fatalf("evidence = %+v", ev)
	}
	if ev.ChallengeKind != "AWS WAF challenge" {
		t.Fatalf("challenge kind = %q", ev.ChallengeKind)
	}
}

func TestInspectDataDomeChallenge(t *testing.T) {
	ev := Inspect(map[string][]string{
		"Server":     {"DataDome"},
		"X-Datadome": {"protected"},
	}, nil, "Access to this page has been denied", 403)
	if ev.Provider != "DataDome" || ev.WAFProvider != "DataDome" ||
		!ev.Challenge || !ev.AnycastLikely {
		t.Fatalf("evidence = %+v", ev)
	}
}

func TestInspectDoesNotCallSuccessPageAChallenge(t *testing.T) {
	ev := Inspect(map[string][]string{
		"Server": {"nginx"},
	}, nil, "Security check", 200)
	if ev.Challenge || ev.WAFProvider != "" || ev.ChallengeKind != "" {
		t.Fatalf("evidence = %+v", ev)
	}
}

func TestInspectChinaCDNIsNotAnycast(t *testing.T) {
	ev := Inspect(map[string][]string{
		"EagleId": {"example"},
	}, nil, "", 200)
	if ev.Provider != "Alibaba Cloud CDN" || ev.AnycastLikely {
		t.Fatalf("evidence = %+v", ev)
	}
}

func TestFromProvider(t *testing.T) {
	ev := FromProvider("Cloudflare")
	if ev.Provider != "Cloudflare" || !ev.AnycastLikely {
		t.Fatalf("evidence = %+v", ev)
	}
	if !slices.Contains(ev.Tags(), "edge:cloudflare") ||
		!slices.Contains(ev.Tags(), "anycast-likely") {
		t.Fatalf("tags = %v", ev.Tags())
	}
	if ev.Challenge || ev.WAFProvider != "" {
		t.Fatalf("CNAME alone must not imply a challenge: %+v", ev)
	}
}
