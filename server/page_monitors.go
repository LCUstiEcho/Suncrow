package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/notify"
)

const (
	pageMonitorTick        = 30 * time.Second
	pageMonitorBatch       = 5
	pageMonitorBodyLimit   = 512 << 10
	pageMonitorContentCap  = 128 << 10
	pageMonitorHTTPTimeout = 15 * time.Second
)

var (
	pageScriptRe  = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	pageStyleRe   = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	pageCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	pageTagRe     = regexp.MustCompile(`(?s)<[^>]+>`)
	pageSpaceRe   = regexp.MustCompile(`\s+`)
)

// PageMonitorScheduler runs content checks inside the panel process. Outbound
// requests are only made after the URL host passes the owning company's scope
// rules, so monitoring cannot become an arbitrary SSRF primitive.
type PageMonitorScheduler struct {
	s    *Server
	tick time.Duration
}

func newPageMonitorScheduler(s *Server) *PageMonitorScheduler {
	return &PageMonitorScheduler{s: s, tick: pageMonitorTick}
}

func (p *PageMonitorScheduler) Run(ctx context.Context) {
	if p.s.m.pg == nil {
		return
	}
	t := time.NewTicker(p.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.runOnce(ctx)
		}
	}
}

func (p *PageMonitorScheduler) runOnce(ctx context.Context) {
	monitors, err := p.s.m.pg.ClaimDuePageMonitors(pageMonitorBatch)
	if err != nil {
		log.Printf("[page-monitor] claim: %v", err)
		return
	}
	for _, m := range monitors {
		p.checkOne(ctx, m)
	}
}

func (p *PageMonitorScheduler) checkOne(ctx context.Context, m db.PageMonitor) {
	rules, err := p.s.m.pg.Companies().GetScope(m.CompanyID)
	if err != nil {
		p.finish(m, "", "", false, "load company scope: "+err.Error())
		return
	}
	if !companyScopeAllowsURL(rules, m.URL) {
		p.finish(m, "", "", false, "URL host is outside the company's scope rules")
		return
	}
	body, err := fetchPageText(ctx, m.URL)
	if err != nil {
		p.finish(m, "", "", false, err.Error())
		return
	}
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	changed := m.LastHash != "" && m.LastHash != hash
	p.finish(m, body, hash, changed, "")
	if !changed {
		return
	}
	p.notifyChanged(ctx, m)
}

func (p *PageMonitorScheduler) finish(m db.PageMonitor, content, hash string, changed bool, errText string) {
	if err := p.s.m.pg.FinishPageMonitorCheck(m.ID, content, hash, changed, errText); err != nil {
		log.Printf("[page-monitor] finish %d: %v", m.ID, err)
	}
}

func (p *PageMonitorScheduler) notifyChanged(ctx context.Context, m db.PageMonitor) {
	var company string
	_ = p.s.m.pg.QueryRow(`SELECT COALESCE(name,'') FROM companies WHERE id=$1`, m.CompanyID).Scan(&company)
	base := notifyPublicBaseURL(p.s.m.pg)
	detailURL := ""
	if base != "" {
		detailURL = strings.TrimRight(base, "/") + "/scan/page-monitors"
	}
	if strings.TrimSpace(company) == "" {
		company = "-"
	}
	snap := notify.Snapshot{
		Kind:          notify.EventPageChanged,
		Headline:      "Page content changed: " + m.URL,
		Summary:       fmt.Sprintf("Company: %s · URL: %s", company, m.URL),
		DetailURL:     detailURL,
		PageMonitorID: m.ID,
		PageURL:       m.URL,
	}
	if _, err := p.s.m.pg.AddNotificationEvent(ctx, notify.EventPageChanged, 0, snap); err != nil {
		log.Printf("[page-monitor] notify %d: %v", m.ID, err)
	}
}

// companyScopeAllowsURL authorizes a URL against domain/IP/CIDR rules. Keyword
// and ICP rules never authorize a network fetch; they are attribution rules.
func companyScopeAllowsURL(rules []db.ScopeRule, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	root, _ := db.RootDomain(host)
	for _, rule := range rules {
		switch rule.Kind {
		case "domain":
			if rule.Domain != "" && root == rule.Domain {
				return true
			}
		case "ip", "cidr":
			if rule.Net == "" || ip == nil {
				continue
			}
			_, network, err := net.ParseCIDR(rule.Net)
			if err == nil && network.Contains(ip) {
				return true
			}
		}
	}
	return false
}

func fetchPageText(ctx context.Context, rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	host := strings.ToLower(u.Hostname())
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   pageMonitorHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			if strings.ToLower(req.URL.Hostname()) != host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Suncrow-PageMonitor/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d from target", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, pageMonitorBodyLimit))
	if err != nil {
		return "", err
	}
	text := normalizePageText(string(raw), resp.Header.Get("Content-Type"))
	if text == "" {
		text = "(empty page)"
	}
	if len(text) > pageMonitorContentCap {
		cut := pageMonitorContentCap
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "\n… (truncated)"
	}
	return text, nil
}

func normalizePageText(raw, contentType string) string {
	if strings.Contains(strings.ToLower(contentType), "html") ||
		strings.Contains(strings.ToLower(raw[:min(len(raw), 512)]), "<html") {
		raw = pageScriptRe.ReplaceAllString(raw, " ")
		raw = pageStyleRe.ReplaceAllString(raw, " ")
		raw = pageCommentRe.ReplaceAllString(raw, " ")
		raw = pageTagRe.ReplaceAllString(raw, " ")
		raw = html.UnescapeString(raw)
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(pageSpaceRe.ReplaceAllString(lines[i], " "))
	}
	out := strings.TrimSpace(strings.Join(lines, "\n"))
	for strings.Contains(out, "\n\n\n") {
		out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	}
	return out
}
