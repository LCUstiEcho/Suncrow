// Package takeover classifies dangling CNAME evidence for subdomain takeover
// review. DNS evidence is a candidate signal, never proof that a third party
// can claim the target.
package takeover

import (
	"sort"
	"strings"
)

const maxChainLength = 16

// Link is one observed CNAME edge.
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Evidence is stored under assets.extra.takeover. Dangling means the final
// provider target returned NXDOMAIN or no address records during the latest
// collection. It does not prove the target is claimable.
type Evidence struct {
	Provider   string   `json:"provider,omitempty"`
	CNAMEChain []string `json:"cname_chain,omitempty"`
	Target     string   `json:"target,omitempty"`
	Dangling   bool     `json:"dangling,omitempty"`
	DNSStatus  string   `json:"dns_status,omitempty"`
	Signals    []string `json:"signals,omitempty"`
}

// Empty reports whether no useful takeover context was observed.
func (e Evidence) Empty() bool {
	return e.Provider == "" && len(e.CNAMEChain) == 0 && e.Target == ""
}

// Candidate reports a supported provider with a dangling final target.
func (e Evidence) Candidate() bool {
	return e.Provider != "" && e.Dangling
}

// Tags returns stable filter labels. Only a dangling target is tagged as a
// candidate; provider context alone is not a takeover claim.
func (e Evidence) Tags() []string {
	var tags []string
	if e.Candidate() {
		tags = append(tags, "takeover-candidate", "takeover:"+slug(e.Provider))
	}
	return tags
}

// BuildChain follows observed CNAME edges starting at host. Unknown links stop
// the walk instead of inventing a target.
func BuildChain(host string, links []Link) []string {
	next := make(map[string]string, len(links))
	for _, link := range links {
		from := normalizeHost(link.From)
		to := normalizeHost(link.To)
		if from != "" && to != "" {
			next[from] = to
		}
	}
	current := normalizeHost(host)
	if current == "" {
		return nil
	}
	seen := map[string]bool{current: true}
	var chain []string
	for len(chain) < maxChainLength {
		target, ok := next[current]
		if !ok || target == "" || seen[target] {
			break
		}
		seen[target] = true
		chain = append(chain, target)
		current = target
	}
	return chain
}

// Assess combines a CNAME chain with the final target's DNS status. status is
// "resolved", "nxdomain", "nodata" or empty when the check was skipped.
func Assess(chain []string, status string) Evidence {
	ev := Evidence{CNAMEChain: uniqueHosts(chain)}
	if len(ev.CNAMEChain) > 0 {
		ev.Target = ev.CNAMEChain[len(ev.CNAMEChain)-1]
		ev.Provider = ProviderForHost(ev.Target)
	}
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "nxdomain", "nodata":
		ev.DNSStatus = status
		ev.Dangling = ev.Provider != ""
		ev.Signals = append(ev.Signals, "dns:"+status)
	}
	if ev.Provider != "" {
		ev.Signals = append(ev.Signals, "provider:"+slug(ev.Provider))
	}
	ev.Signals = sortedUnique(ev.Signals)
	return ev
}

// ProviderForHost returns a supported hosting provider when host ends in one of
// its known service suffixes.
func ProviderForHost(host string) string {
	host = normalizeHost(host)
	if host == "" {
		return ""
	}
	for _, entry := range providers {
		if host == entry.suffix || strings.HasSuffix(host, "."+entry.suffix) {
			return entry.name
		}
	}
	return ""
}

type provider struct {
	suffix string
	name   string
}

// Keep this list conservative: every entry is a service where a dangling CNAME
// commonly warrants manual ownership verification.
var providers = []provider{
	{suffix: "github.io", name: "GitHub Pages"},
	{suffix: "herokuapp.com", name: "Heroku"},
	{suffix: "herokudns.com", name: "Heroku"},
	{suffix: "herokussl.com", name: "Heroku"},
	{suffix: "s3.amazonaws.com", name: "AWS S3"},
	{suffix: "elasticbeanstalk.com", name: "AWS Elastic Beanstalk"},
	{suffix: "azurewebsites.net", name: "Azure App Service"},
	{suffix: "cloudapp.azure.com", name: "Azure"},
	{suffix: "trafficmanager.net", name: "Azure Traffic Manager"},
	{suffix: "azurefd.net", name: "Azure Front Door"},
	{suffix: "netlify.app", name: "Netlify"},
	{suffix: "netlify.com", name: "Netlify"},
	{suffix: "vercel-dns.com", name: "Vercel"},
	{suffix: "vercel.app", name: "Vercel"},
	{suffix: "pages.dev", name: "Cloudflare Pages"},
	{suffix: "workers.dev", name: "Cloudflare Workers"},
	{suffix: "myshopify.com", name: "Shopify"},
	{suffix: "pantheonsite.io", name: "Pantheon"},
	{suffix: "wordpress.com", name: "WordPress.com"},
	{suffix: "ghost.io", name: "Ghost"},
	{suffix: "webflow.io", name: "Webflow"},
	{suffix: "surge.sh", name: "Surge"},
	{suffix: "bitbucket.io", name: "Bitbucket"},
	{suffix: "cargo.site", name: "Cargo"},
	{suffix: "readme.io", name: "ReadMe"},
	{suffix: "statuspage.io", name: "Statuspage"},
	{suffix: "zendesk.com", name: "Zendesk"},
	{suffix: "freshdesk.com", name: "Freshdesk"},
	{suffix: "intercom.help", name: "Intercom"},
	{suffix: "unbouncepages.com", name: "Unbounce"},
	{suffix: "launchrock.co", name: "LaunchRock"},
	{suffix: "smugmug.com", name: "SmugMug"},
	{suffix: "strikinglydns.com", name: "Strikingly"},
	{suffix: "tilda.ws", name: "Tilda"},
	{suffix: "wix.com", name: "Wix"},
	{suffix: "fly.dev", name: "Fly.io"},
	{suffix: "onrender.com", name: "Render"},
	{suffix: "kinsta.cloud", name: "Kinsta"},
	{suffix: "wpengine.com", name: "WP Engine"},
	{suffix: "bubbleapps.io", name: "Bubble"},
}

func normalizeHost(value string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
}

func uniqueHosts(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = normalizeHost(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func sortedUnique(values []string) []string {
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
