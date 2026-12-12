// Package edge identifies CDN/WAF edge services, browser challenges and
// provider-managed anycast edges from HTTP response metadata. It does not make
// network requests; callers pass headers already collected by httpx or
// fingerprintx.
package edge

import (
	"sort"
	"strings"
)

// Evidence is the normalized edge classification for one HTTP response.
// AnycastLikely means a provider-specific global edge header was observed; it
// is not a claim that the address was confirmed by multiple vantage points.
type Evidence struct {
	Provider      string   `json:"provider,omitempty"`
	WAFProvider   string   `json:"waf_provider,omitempty"`
	Challenge     bool     `json:"challenge,omitempty"`
	ChallengeKind string   `json:"challenge_kind,omitempty"`
	AnycastLikely bool     `json:"anycast_likely,omitempty"`
	Signals       []string `json:"signals,omitempty"`
}

// Empty reports whether the response yielded no edge evidence.
func (e Evidence) Empty() bool {
	return e.Provider == "" && e.WAFProvider == "" && !e.Challenge &&
		!e.AnycastLikely && len(e.Signals) == 0
}

// DisplayProvider returns the best provider name for the asset CDN column.
func (e Evidence) DisplayProvider() string {
	if e.Provider != "" {
		return e.Provider
	}
	return e.WAFProvider
}

// Tags returns stable, filterable asset tags.
func (e Evidence) Tags() []string {
	var tags []string
	if e.Provider != "" {
		tags = append(tags, "edge:"+slug(e.Provider))
	}
	if e.WAFProvider != "" {
		tags = append(tags, "waf", "waf:"+slug(e.WAFProvider))
	}
	if e.Challenge {
		tags = append(tags, "waf-challenge")
	}
	if e.AnycastLikely {
		tags = append(tags, "anycast-likely")
	}
	return uniqueSorted(tags)
}

// FromProvider classifies a provider already identified from DNS CNAME
// preflight. It never marks a WAF or challenge from a CNAME alone.
func FromProvider(provider string) Evidence {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return Evidence{}
	}
	ev := Evidence{Provider: provider}
	ev.addSignal("edge:" + slug(provider))
	switch strings.ToLower(provider) {
	case "cloudflare", "cloudflare pages", "cloudflare workers",
		"akamai", "amazon cloudfront", "cloudfront", "fastly", "imperva",
		"sucuri", "azure cdn", "azure front door", "google frontend":
		ev.AnycastLikely = true
		ev.addSignal("anycast:cname")
	}
	ev.Signals = uniqueSorted(ev.Signals)
	return ev
}

// Inspect classifies one HTTP response. statusCode may be zero when the
// collector did not expose a status.
func Inspect(headers map[string][]string, technologies []string, title string, statusCode int) Evidence {
	h := normalizeHeaders(headers)
	tech := lowerSet(technologies)
	title = strings.ToLower(strings.TrimSpace(title))

	var ev Evidence
	switch {
	case has(h, "cf-ray") || has(h, "cf-cache-status") ||
		contains(h.value("server"), "cloudflare") || tech["cloudflare"]:
		ev.Provider = "Cloudflare"
		ev.addSignal("edge:cloudflare")
		if has(h, "cf-ray") {
			ev.AnycastLikely = true
			ev.addSignal("anycast:cf-ray")
		}
	case has(h, "akamai-grn") || has(h, "x-akamai-transformed") ||
		contains(h.value("server"), "akamaighost"):
		ev.Provider = "Akamai"
		ev.addSignal("edge:akamai")
		if has(h, "akamai-grn") {
			ev.AnycastLikely = true
			ev.addSignal("anycast:akamai-grn")
		}
	case has(h, "x-amz-cf-id") || has(h, "x-amz-cf-pop") ||
		contains(h.value("server"), "cloudfront") || contains(h.value("via"), "cloudfront"):
		ev.Provider = "Amazon CloudFront"
		ev.addSignal("edge:cloudfront")
		if has(h, "x-amz-cf-pop") {
			ev.AnycastLikely = true
			ev.addSignal("anycast:x-amz-cf-pop")
		}
	case has(h, "x-fastly-request-id") || has(h, "fastly-debug-digest") ||
		contains(h.value("server"), "fastly"):
		ev.Provider = "Fastly"
		ev.addSignal("edge:fastly")
		if has(h, "x-fastly-request-id") {
			ev.AnycastLikely = true
			ev.addSignal("anycast:x-fastly-request-id")
		}
	case has(h, "x-iinfo") || contains(h.value("x-cdn"), "imperva") ||
		contains(h.value("server"), "incapsula"):
		ev.Provider = "Imperva"
		ev.WAFProvider = "Imperva"
		ev.AnycastLikely = true
		ev.addSignal("edge:imperva", "waf:imperva", "anycast:x-iinfo")
	case has(h, "x-sucuri-id") || has(h, "x-sucuri-cache") ||
		contains(h.value("server"), "sucuri"):
		ev.Provider = "Sucuri"
		ev.WAFProvider = "Sucuri"
		ev.AnycastLikely = true
		ev.addSignal("edge:sucuri", "waf:sucuri", "anycast:x-sucuri-id")
	case has(h, "x-azure-ref") || hasPrefix(h, "x-fd-"):
		ev.Provider = "Azure Front Door"
		ev.addSignal("edge:azure-front-door")
		if has(h, "x-azure-ref") {
			ev.AnycastLikely = true
			ev.addSignal("anycast:x-azure-ref")
		}
	case contains(h.value("server"), "google frontend") || contains(h.value("via"), "google"):
		ev.Provider = "Google Frontend"
		ev.AnycastLikely = true
		ev.addSignal("edge:google-frontend", "anycast:google-frontend")
	case has(h, "eagleid") || has(h, "ali-swift-global-savetime") || has(h, "x-swift-savetime"):
		ev.Provider = "Alibaba Cloud CDN"
		ev.addSignal("edge:alibaba-cloud-cdn")
	case has(h, "x-nws-log-uuid"):
		ev.Provider = "Tencent Cloud CDN"
		ev.addSignal("edge:tencent-cloud-cdn")
	}

	switch {
	case has(h, "x-datadome") || hasPrefix(h, "x-dd-") || contains(h.value("server"), "datadome"):
		setWAF(&ev, "DataDome")
		ev.AnycastLikely = true
		ev.addSignal("anycast:x-datadome")
	case hasPrefix(h, "x-px-") || contains(h.value("server"), "perimeterx"):
		setWAF(&ev, "PerimeterX")
		ev.AnycastLikely = true
		ev.addSignal("anycast:perimeterx")
	case hasPrefix(h, "x-kpsdk-") || contains(h.value("server"), "kasada"):
		setWAF(&ev, "Kasada")
		ev.AnycastLikely = true
		ev.addSignal("anycast:kasada")
	case has(h, "x-amzn-waf-action"):
		setWAF(&ev, "AWS WAF")
	case has(h, "x-wa-info") || hasPrefix(h, "x-f5-"):
		setWAF(&ev, "F5 BIG-IP ASM")
	case hasPrefix(h, "x-sigsci-"):
		setWAF(&ev, "Signal Sciences")
	case hasPrefix(h, "x-barracuda-"):
		setWAF(&ev, "Barracuda WAF")
	}
	if ev.Provider == "" {
		ev.Provider = ev.WAFProvider
	}

	detectChallenge(h, title, statusCode, &ev)
	ev.Signals = uniqueSorted(ev.Signals)
	if len(ev.Signals) > 16 {
		ev.Signals = ev.Signals[:16]
	}
	return ev
}

func detectChallenge(h headerView, title string, statusCode int, ev *Evidence) {
	challengeStatus := statusCode == 0 || statusCode == 401 || statusCode == 403 ||
		statusCode == 429 || statusCode == 503
	if !challengeStatus {
		return
	}
	set := func(provider, kind, signal string) {
		ev.Challenge = true
		ev.ChallengeKind = kind
		if provider != "" {
			setWAF(ev, provider)
		}
		ev.addSignal(signal)
		if statusCode > 0 {
			ev.addSignal("status:" + itoa(statusCode))
		}
	}

	mitigated := strings.ToLower(h.value("cf-mitigated"))
	if strings.Contains(mitigated, "challenge") {
		set("Cloudflare", "Cloudflare managed challenge", "header:cf-mitigated")
		return
	}
	awsAction := strings.ToLower(h.value("x-amzn-waf-action"))
	if strings.Contains(awsAction, "challenge") || strings.Contains(awsAction, "captcha") {
		set("AWS WAF", "AWS WAF challenge", "header:x-amzn-waf-action")
		return
	}

	if phrase := challengeTitle(title); phrase != "" && (statusCode == 0 || statusCode >= 400) {
		provider := ev.WAFProvider
		kind := "Browser challenge"
		if provider != "" {
			kind = provider + " browser challenge"
		}
		set(provider, kind, "title:"+phrase)
		return
	}

	switch {
	case ev.WAFProvider == "DataDome" && (statusCode == 403 || statusCode == 429):
		set("DataDome", "DataDome challenge", "waf:datadome")
	case ev.WAFProvider == "PerimeterX" && (statusCode == 403 || statusCode == 429):
		set("PerimeterX", "PerimeterX challenge", "waf:perimeterx")
	case ev.WAFProvider == "Kasada" && (statusCode == 403 || statusCode == 429):
		set("Kasada", "Kasada challenge", "waf:kasada")
	case ev.WAFProvider == "Imperva" && statusCode == 403 &&
		contains(h.value("x-cdn"), "imperva"):
		set("Imperva", "Imperva challenge", "waf:imperva")
	}
}

func challengeTitle(title string) string {
	for _, phrase := range []string{
		"just a moment",
		"attention required! | cloudflare",
		"checking your browser",
		"enable javascript and cookies to continue",
		"verify you are human",
		"are you a robot",
		"i'm not a robot",
		"complete the security check",
		"please complete the challenge",
		"pardon our interruption",
		"unusual traffic",
		"incapsula incident id",
		"access to this page has been denied",
		"captcha",
	} {
		if strings.Contains(title, phrase) {
			return phrase
		}
	}
	return ""
}

func setWAF(ev *Evidence, provider string) {
	if provider == "" {
		return
	}
	if ev.WAFProvider == "" {
		ev.WAFProvider = provider
	}
	ev.addSignal("waf:" + slug(provider))
}

func (e *Evidence) addSignal(values ...string) {
	e.Signals = append(e.Signals, values...)
}

type headerView map[string][]string

func normalizeHeaders(headers map[string][]string) headerView {
	out := make(headerView, len(headers))
	for key, values := range headers {
		// httpx emits normalized JSON keys with underscores (cf_ray,
		// cf_mitigated), while a Go http.Header uses hyphens. Treat both as
		// the same header so the same signature works for every collector.
		key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "_", "-")
		if key == "" {
			continue
		}
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" {
				out[key] = append(out[key], value)
			}
		}
	}
	return out
}

func (h headerView) value(key string) string {
	return strings.ToLower(strings.Join(h[strings.ToLower(key)], " "))
}

func has(h headerView, key string) bool {
	return len(h[strings.ToLower(key)]) > 0
}

func hasPrefix(h headerView, prefix string) bool {
	prefix = strings.ToLower(prefix)
	for key := range h {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func contains(value, needle string) bool {
	return needle != "" && strings.Contains(strings.ToLower(value), needle)
}

func lowerSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			out[value] = true
		}
	}
	return out
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

func slug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	dash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	return string(buf[i:])
}
