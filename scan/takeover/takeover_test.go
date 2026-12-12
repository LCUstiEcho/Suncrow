package takeover

import (
	"reflect"
	"testing"
)

func TestBuildChainAndAssessDanglingProvider(t *testing.T) {
	chain := BuildChain("app.example.com.", []Link{
		{From: "app.example.com", To: "preview.example.github.io."},
		{From: "preview.example.github.io", To: "edge.example.github.io"},
		{From: "edge.example.github.io", To: "loop.example.github.io"},
		{From: "loop.example.github.io", To: "preview.example.github.io"},
	})
	want := []string{"preview.example.github.io", "edge.example.github.io", "loop.example.github.io"}
	if !reflect.DeepEqual(chain, want) {
		t.Fatalf("chain = %#v, want %#v", chain, want)
	}

	ev := Assess(chain, "nxdomain")
	if !ev.Candidate() || ev.Provider != "GitHub Pages" || ev.Target != want[len(want)-1] {
		t.Fatalf("evidence = %+v", ev)
	}
	if got := ev.Tags(); !reflect.DeepEqual(got, []string{"takeover-candidate", "takeover:github-pages"}) {
		t.Fatalf("tags = %#v", got)
	}
}

func TestAssessResolvedTargetIsNotCandidate(t *testing.T) {
	ev := Assess([]string{"app.herokuapp.com"}, "resolved")
	if ev.Provider != "Heroku" || ev.Dangling || ev.Candidate() || len(ev.Tags()) != 0 {
		t.Fatalf("evidence = %+v tags=%v", ev, ev.Tags())
	}
}

func TestProviderSuffixBoundary(t *testing.T) {
	tests := map[string]string{
		"app.github.io":           "GitHub Pages",
		"notgithub.io":            "",
		"evilgithub.io":           "",
		"site.netlify.app":        "Netlify",
		"bucket.s3.amazonaws.com": "AWS S3",
		"unknown.example.com":     "",
	}
	for host, want := range tests {
		if got := ProviderForHost(host); got != want {
			t.Errorf("ProviderForHost(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestUnknownProviderDanglingIsEvidenceButNotCandidate(t *testing.T) {
	ev := Assess([]string{"missing.example.invalid"}, "nodata")
	if ev.DNSStatus != "nodata" || ev.Dangling || ev.Candidate() {
		t.Fatalf("evidence = %+v", ev)
	}
	if !reflect.DeepEqual(ev.Signals, []string{"dns:nodata"}) {
		t.Fatalf("signals = %#v", ev.Signals)
	}
}
