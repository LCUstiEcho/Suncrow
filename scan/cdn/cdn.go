// Package cdn classifies a hostname as CDN/WAF-fronted from its DNS CNAME.
// The lookup is passive with respect to the target (DNS only) and is used
// before port scanning so a customer hostname does not turn into a scan of a
// shared edge node.
package cdn

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// Result is one DNS preflight observation. Provider is empty when the host is
// not recognized as an edge-hosted name.
type Result struct {
	Host     string `json:"host"`
	CNAME    string `json:"cname,omitempty"`
	Provider string `json:"provider,omitempty"`
}

// Detected reports whether a provider suffix matched.
func (r Result) Detected() bool { return strings.TrimSpace(r.Provider) != "" }

// Detector resolves CNAMEs. Lookup is injectable for tests.
type Detector struct {
	Lookup func(ctx context.Context, host string) (string, error)
}

func (d Detector) lookup(ctx context.Context, host string) (string, error) {
	if d.Lookup != nil {
		return d.Lookup(ctx, host)
	}
	return net.DefaultResolver.LookupCNAME(ctx, host)
}

// Detect returns the canonical name and a provider when the CNAME suffix is a
// known CDN/WAF edge. Unknown suffixes are not errors.
func (d Detector) Detect(ctx context.Context, host string) (Result, error) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return Result{}, fmt.Errorf("host is required")
	}
	cname, err := d.lookup(ctx, host)
	if err != nil {
		return Result{Host: host}, err
	}
	cname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(cname)), ".")
	if cname == host {
		cname = ""
	}
	return Result{Host: host, CNAME: cname, Provider: ProviderForCNAME(cname)}, nil
}

type suffixProvider struct {
	suffix   string
	provider string
}

// Suffixes are matched on label boundaries so "notcloudflare.net" does not
// match "cloudflare.net".
var suffixProviders = []suffixProvider{
	{"cloudflare.net", "Cloudflare"},
	{"cloudflare.com", "Cloudflare"},
	{"cloudflare-dns.com", "Cloudflare"},
	{"akamaiedge.net", "Akamai"},
	{"edgekey.net", "Akamai"},
	{"edgesuite.net", "Akamai"},
	{"akamai.net", "Akamai"},
	{"akamaihd.net", "Akamai"},
	{"akamaitechnologies.com", "Akamai"},
	{"fastly.net", "Fastly"},
	{"fastlylb.net", "Fastly"},
	{"cloudfront.net", "Amazon CloudFront"},
	{"azureedge.net", "Azure CDN"},
	{"trafficmanager.net", "Azure Traffic Manager"},
	{"trafficmanager.cn", "Azure China"},
	{"edgecastcdn.net", "Edgio"},
	{"systemcdn.net", "Edgio"},
	{"cdn77.org", "CDN77"},
	{"b-cdn.net", "Bunny CDN"},
	{"bunnycdn.com", "Bunny CDN"},
	{"incapsula.com", "Imperva"},
	{"impervadns.net", "Imperva"},
	{"sucuri.net", "Sucuri"},
	{"hwcdn.net", "Huawei Cloud CDN"},
	{"alicdn.com", "Alibaba Cloud CDN"},
	{"alikunlun.com", "Alibaba Cloud CDN"},
	{"kunlun.com", "Alibaba Cloud CDN"},
	{"kunluncn.com", "Alibaba Cloud CDN"},
	{"dnsv1.com", "Tencent Cloud CDN"},
	{"qcloudcdn.com", "Tencent Cloud CDN"},
	{"cdngslb.com", "Tencent Cloud CDN"},
	{"wscloudcdn.com", "Wangsu"},
	{"wscdns.com", "Wangsu"},
	{"chinacache.com", "ChinaCache"},
	{"lxdns.com", "ChinaCache"},
	{"jiasule.com", "Jiasule"},
	{"stackpathdns.com", "StackPath"},
	{"ksyuncdn.com", "Kingsoft Cloud CDN"},
	{"upyun.com", "UPYUN"},
	{"qiniucdn.com", "Qiniu CDN"},
	{"qbox.me", "Qiniu"},
	{"netlify.app", "Netlify"},
	{"vercel.app", "Vercel"},
	{"pages.dev", "Cloudflare Pages"},
	{"workers.dev", "Cloudflare Workers"},
	{"github.io", "GitHub Pages"},
	{"herokuapp.com", "Heroku"},
}

func init() {
	// Longest suffix wins so a more specific provider is not shadowed.
	sort.SliceStable(suffixProviders, func(i, j int) bool {
		return len(suffixProviders[i].suffix) > len(suffixProviders[j].suffix)
	})
}

// ProviderForCNAME maps a CNAME to a provider name. It is exported so the
// control plane and tests share one list.
func ProviderForCNAME(cname string) string {
	cname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(cname)), ".")
	if cname == "" {
		return ""
	}
	for _, entry := range suffixProviders {
		if cname == entry.suffix || strings.HasSuffix(cname, "."+entry.suffix) {
			return entry.provider
		}
	}
	return ""
}

// ResolveTimeout bounds one CNAME lookup.
const ResolveTimeout = 1500 * time.Millisecond
