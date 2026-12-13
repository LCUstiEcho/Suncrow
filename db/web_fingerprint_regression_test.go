package db

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

// fingerprintConstraint collects the positive and negative body/header/title
// fragments needed to satisfy one branch of a fingerprint expression.
type fingerprintConstraint struct {
	positive map[string][]string
	negative map[string][]string
}

func newFingerprintConstraint() *fingerprintConstraint {
	return &fingerprintConstraint{
		positive: map[string][]string{},
		negative: map[string][]string{},
	}
}

func (c *fingerprintConstraint) clone() *fingerprintConstraint {
	out := newFingerprintConstraint()
	for location, values := range c.positive {
		out.positive[location] = append([]string(nil), values...)
	}
	for location, values := range c.negative {
		out.negative[location] = append([]string(nil), values...)
	}
	return out
}

func (c *fingerprintConstraint) merge(other *fingerprintConstraint) *fingerprintConstraint {
	out := c.clone()
	for location, values := range other.positive {
		out.positive[location] = append(out.positive[location], values...)
	}
	for location, values := range other.negative {
		out.negative[location] = append(out.negative[location], values...)
	}
	for location := range out.positive {
		if !out.locationConsistent(location) {
			return nil
		}
	}
	for location := range out.negative {
		if !out.locationConsistent(location) {
			return nil
		}
	}
	return out
}

func (c *fingerprintConstraint) add(location, matchType, pattern string) *fingerprintConstraint {
	out := c.clone()
	if matchType == "not_contains" {
		out.negative[location] = append(out.negative[location], pattern)
	} else {
		out.positive[location] = append(out.positive[location], pattern)
	}
	if !out.locationConsistent(location) {
		return nil
	}
	return out
}

func (c *fingerprintConstraint) locationConsistent(location string) bool {
	joined := strings.Join(c.positive[location], "\n")
	for _, forbidden := range c.negative[location] {
		if strings.Contains(joined, forbidden) {
			return false
		}
	}
	return true
}

// fingerprintAlternatives returns every satisfiable assignment for a node,
// capped to keep pathological OR trees bounded.
func fingerprintAlternatives(node *fingerprintExprNode) []*fingerprintConstraint {
	if len(node.Conditions) == 0 {
		next := newFingerprintConstraint().add(node.Location, node.MatchType, node.patternLower)
		if next == nil {
			return nil
		}
		return []*fingerprintConstraint{next}
	}
	if node.Logic == "OR" {
		out := []*fingerprintConstraint{}
		for i := range node.Conditions {
			out = append(out, fingerprintAlternatives(&node.Conditions[i])...)
			if len(out) >= 64 {
				return out[:64]
			}
		}
		return out
	}
	out := []*fingerprintConstraint{newFingerprintConstraint()}
	for i := range node.Conditions {
		child := fingerprintAlternatives(&node.Conditions[i])
		if len(child) == 0 {
			return nil
		}
		next := []*fingerprintConstraint{}
		for _, base := range out {
			for _, branch := range child {
				if merged := base.merge(branch); merged != nil {
					next = append(next, merged)
				}
				if len(next) >= 64 {
					break
				}
			}
			if len(next) >= 64 {
				break
			}
		}
		if len(next) == 0 {
			return nil
		}
		out = next
	}
	return out
}

func fingerprintSyntheticAsset(roots []fingerprintExprNode) (*ingest.Asset, bool) {
	for i := range roots {
		alternatives := fingerprintAlternatives(&roots[i])
		if len(alternatives) == 0 {
			continue
		}
		constraint := alternatives[0]
		title := fixtureField(constraint.positive["title"], constraint.negative["title"], "suncrow benign title")
		body := fixtureField(constraint.positive["body"], constraint.negative["body"], "suncrow benign body")
		headers := fixtureHeaders(constraint.positive["header"], constraint.negative["header"])
		if title == "" || body == "" {
			continue
		}
		return &ingest.Asset{
			Type:                "service",
			URL:                 "https://fixture.example.com/",
			PageTitle:           title,
			ResponseHeaders:     headers,
			ResponseBodyPreview: body,
		}, true
	}
	return nil, false
}

func fixtureField(positive, negative []string, filler string) string {
	if len(positive) > 0 {
		return strings.Join(positive, "\n")
	}
	if len(negative) == 0 {
		return filler
	}
	for _, candidate := range []string{filler, "suncrow", "fixture"} {
		ok := true
		for _, forbidden := range negative {
			if strings.Contains(candidate, forbidden) {
				ok = false
				break
			}
		}
		if ok {
			return candidate
		}
	}
	return ""
}

func fixtureHeaders(positive, negative []string) map[string][]string {
	out := map[string][]string{}
	for _, pattern := range positive {
		key, value := pattern, "1"
		if idx := strings.Index(pattern, ": "); idx > 0 {
			key, value = pattern[:idx], pattern[idx+2:]
		}
		out[key] = append(out[key], value)
	}
	if len(out) == 0 && len(negative) > 0 {
		out["x-suncrow"] = []string{"benign"}
	}
	if len(out) == 0 {
		return nil
	}
	var lines []string
	for key, values := range out {
		for _, value := range values {
			lines = append(lines, key+": "+value)
		}
	}
	joined := strings.ToLower(strings.Join(lines, "\n"))
	for _, forbidden := range negative {
		if strings.Contains(joined, forbidden) {
			return nil
		}
	}
	return out
}

func bundledFingerprintRules(t *testing.T) []WebFingerprintExpressionRule {
	t.Helper()
	pack, err := readBundledFingerprintPack()
	if err != nil {
		t.Fatal(err)
	}
	rules := make([]WebFingerprintExpressionRule, 0, len(pack.Rules))
	for _, seed := range pack.Rules {
		expr := seed.Expression
		if !compileExpression(&expr) {
			t.Fatalf("rule %s did not compile", seed.FingerprintID)
		}
		rules = append(rules, WebFingerprintExpressionRule{
			FingerprintID: seed.FingerprintID,
			Technology:    seed.Technology,
			Roots:         expr.Roots,
			Anchors:       expressionAnchors(expr.Roots),
		})
	}
	return rules
}

func TestBundledFingerprintPackSyntheticRecall(t *testing.T) {
	rules := bundledFingerprintRules(t)
	notSatisfiable := 0
	anchorless := 0
	mismatched := 0
	var anchorlessIDs []string
	for _, rule := range rules {
		if len(rule.Anchors) == 0 {
			anchorless++
			if len(anchorlessIDs) < 10 {
				anchorlessIDs = append(anchorlessIDs, rule.FingerprintID)
			}
			continue
		}
		asset, ok := fingerprintSyntheticAsset(rule.Roots)
		if !ok {
			notSatisfiable++
			continue
		}
		got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset)
		if !slices.Contains(got, rule.Technology) {
			mismatched++
			if mismatched <= 10 {
				t.Logf("rule %s (%s) did not match its synthetic asset: %v", rule.FingerprintID, rule.Technology, got)
			}
		}
	}
	t.Logf("rules=%d anchorless=%d unsatisfiable=%d mismatched=%d", len(rules), anchorless, notSatisfiable, mismatched)
	if len(anchorlessIDs) > 0 {
		t.Logf("anchorless sample: %v", anchorlessIDs)
	}
	if mismatched != 0 {
		t.Fatalf("%d bundled rules failed to match a synthetic positive sample", mismatched)
	}
	if notSatisfiable > len(rules)/100 {
		t.Fatalf("%d/%d bundled rules have contradictory or unusable expressions", notSatisfiable, len(rules))
	}
	if anchorless > len(rules)*20/100 {
		t.Fatalf("%d/%d bundled rules have no safe anchor", anchorless, len(rules))
	}
}

func TestBundledFingerprintPackCuratedSamples(t *testing.T) {
	rules := bundledFingerprintRules(t)
	cases := []struct {
		name string
		tech string
		head map[string][]string
		body string
	}{
		{
			name: "nginx",
			tech: "Nginx",
			head: map[string][]string{"Server": {"nginx/1.24.0"}},
		},
		{
			name: "jenkins",
			tech: "Jenkins",
			head: map[string][]string{"X-Jenkins": {"2.440"}},
		},
		{
			name: "gitlab",
			tech: "GitLab",
			head: map[string][]string{"Set-Cookie": {"_gitlab_session=fixture"}},
		},
		{
			name: "phpmyadmin",
			tech: "phpMyAdmin",
			head: map[string][]string{"Set-Cookie": {"phpmyadmin=fixture"}},
		},
		{
			name: "wordpress",
			tech: "WordPress",
			head: map[string][]string{"X-Pingback": {"https://example.com/xmlrpc.php"}},
			body: `<html><head><link rel="stylesheet" href="/wp-includes/css/dashicons.min.css"></head></html>`,
		},
		{
			name: "confluence",
			tech: "ATLASSIAN-Confluence",
			head: map[string][]string{"X-Confluence-Request-Time": {"42"}},
		},
		{
			name: "jira",
			tech: "ATLASSIAN-JIRA",
			body: `<script>window.JIRA = {jira.webresources: []};</script>`,
		},
		{
			name: "tomcat",
			tech: "Apache-Tomcat",
			head: map[string][]string{"Server": {"Apache-Coyote/1.1"}},
			body: `<html><head><link href="tomcat.css" rel="stylesheet"></head></html>`,
		},
		{
			name: "thinkphp",
			tech: "ThinkPHP",
			head: map[string][]string{"X-Powered-By": {"ThinkPHP"}},
		},
		{
			name: "spring-boot",
			tech: "vmware-SpringBoot-Framework",
			head: map[string][]string{"Server": {"Netty@SpringBoot"}},
			body: `<html><body>Spring Boot fixture</body></html>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asset := &ingest.Asset{
				Type:                "service",
				URL:                 "https://fixture.example.com/",
				PageTitle:           "Fixture",
				ResponseHeaders:     tc.head,
				ResponseBodyPreview: tc.body,
			}
			got := matchWebFingerprintExpressionRules(rules, asset)
			if !slices.Contains(got, tc.tech) {
				t.Fatalf("matched = %v, want %s", got, tc.tech)
			}
		})
	}
}

func TestBundledFingerprintPackBenignSamples(t *testing.T) {
	rules := bundledFingerprintRules(t)
	forbidden := []string{
		"Jenkins", "GitLab", "phpMyAdmin", "WordPress", "ATLASSIAN-Confluence",
		"ATLASSIAN-JIRA", "Apache-Tomcat", "ThinkPHP", "vmware-SpringBoot-Framework",
	}
	samples := []*ingest.Asset{
		{
			Type:                "service",
			URL:                 "https://welcome.example.com/",
			PageTitle:           "Welcome",
			ResponseHeaders:     map[string][]string{"Server": {"nginx/1.24.0"}},
			ResponseBodyPreview: `<html><body><h1>Welcome</h1><p>Hello world.</p></body></html>`,
		},
		{
			Type:                "service",
			URL:                 "https://static.example.com/",
			PageTitle:           "Static site",
			ResponseHeaders:     map[string][]string{"Content-Type": {"text/html"}},
			ResponseBodyPreview: `<html><body><a href="/about">About</a></body></html>`,
		},
	}
	for i, asset := range samples {
		got := matchWebFingerprintExpressionRules(rules, asset)
		for _, tech := range forbidden {
			if slices.Contains(got, tech) {
				t.Errorf("benign sample %d matched %s: %v", i, tech, got)
			}
		}
	}
}

func TestFingerprintSyntheticAssetRequiresAvailableNegativeField(t *testing.T) {
	expr := fingerprintExpression{Roots: []fingerprintExprNode{{
		Logic: "AND",
		Conditions: []fingerprintExprNode{
			{Location: "body", MatchType: "contains", Pattern: "fixture-marker"},
			{Location: "header", MatchType: "not_contains", Pattern: "couchdb"},
		},
	}}}
	if !compileExpression(&expr) {
		t.Fatal("expression did not compile")
	}
	asset, ok := fingerprintSyntheticAsset(expr.Roots)
	if !ok {
		t.Fatal("synthetic asset was not generated")
	}
	rule := WebFingerprintExpressionRule{Technology: "Fixture", Roots: expr.Roots, Anchors: expressionAnchors(expr.Roots)}
	if got := matchWebFingerprintExpressionRules([]WebFingerprintExpressionRule{rule}, asset); len(got) != 1 {
		t.Fatalf("matched = %v, asset=%s", got, fmt.Sprintf("%+v", asset))
	}
}
