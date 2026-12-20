package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	riskIntelTick      = 6 * time.Hour
	riskIntelStartup   = 25 * time.Second
	riskIntelHTTPTime  = 60 * time.Second
	nvdPageSize        = 2000
	epssChunk          = 100
	riskMatcherVersion = "risk-matcher-v1"
)

var riskIntelSyncMu sync.Mutex
var riskIntelQueued atomic.Bool

// queueRiskIntelSync starts one background refresh unless another manual
// refresh is already queued or running.
func (s *Server) queueRiskIntelSync() bool {
	if !riskIntelQueued.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer riskIntelQueued.Store(false)
		if err := s.syncRiskIntel(s.ctx); err != nil {
			log.Printf("[risk-intel] manual sync: %v", err)
		}
	}()
	return true
}

func envURL(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

type riskIntelScheduler struct {
	s    *Server
	tick time.Duration
}

func newRiskIntelScheduler(s *Server) *riskIntelScheduler {
	return &riskIntelScheduler{s: s, tick: riskIntelTick}
}

func (r *riskIntelScheduler) Run(ctx context.Context) {
	if r.s.m == nil || r.s.m.PG() == nil {
		return
	}
	timer := time.NewTimer(riskIntelStartup)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := r.s.syncRiskIntel(ctx); err != nil {
			log.Printf("[risk-intel] sync: %v", err)
		}
		timer.Reset(r.tick)
	}
}

// syncRiskIntel pulls KEV, recent NVD disclosures and EPSS scores, then
// refreshes asset matches for the CVEs touched by this pass.
func (s *Server) syncRiskIntel(ctx context.Context) error {
	pg := s.m.PG()
	if pg == nil {
		return errors.New("postgres is not configured")
	}
	riskIntelSyncMu.Lock()
	defer riskIntelSyncMu.Unlock()

	store := pg.RiskCalendar()
	now := time.Now().UTC()
	assets, err := store.RiskIntelAssets(ctx)
	if err != nil {
		return fmt.Errorf("load assets: %w", err)
	}
	idx := newRiskMatchIndex(assets)

	var problems []string
	var kevProblem, nvdProblem, matchProblem, epssProblem string
	record := func(target *string, message string) {
		problems = append(problems, message)
		if *target == "" {
			*target = message
		}
	}
	touched := map[string]riskCVEMatch{}

	kev, err := fetchKEV(ctx)
	if err != nil {
		record(&kevProblem, "KEV: "+err.Error())
	} else {
		for _, v := range kev {
			cpes := idx.cpesForVendorProduct(v.Vendor, v.Product)
			err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
				CVEID: v.CVEID, Title: v.Name, Description: v.Description,
				Vendor: v.Vendor, Product: v.Product, Severity: v.Severity,
				CVSS: v.CVSS, KEVAddedAt: v.DateAdded, KEVDueAt: v.DueDate,
				RansomwareUse: v.Ransomware, CPEs: cpes, Source: "kev",
			})
			if err != nil {
				record(&kevProblem, "KEV upsert: "+err.Error())
				continue
			}
			touched[v.CVEID] = riskCVEMatch{Vendor: v.Vendor, Product: v.Product, CPEs: cpes}
		}
	}

	nvd, err := fetchNVD(ctx, store)
	if err != nil {
		record(&nvdProblem, "NVD: "+err.Error())
	} else {
		for _, v := range nvd {
			err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
				CVEID: v.CVEID, Title: v.Title, Description: v.Description,
				Vendor: v.Vendor, Product: v.Product, Severity: v.Severity,
				CVSS: v.CVSS, DisclosedAt: v.Published, CPEs: v.CPEs, Source: "nvd",
			})
			if err != nil {
				record(&nvdProblem, "NVD upsert: "+err.Error())
				continue
			}
			touched[v.CVEID] = riskCVEMatch{Vendor: v.Vendor, Product: v.Product, CPEs: v.CPEs}
		}
	}

	// Once a day, rematch every stored CVE against the current inventory. A
	// partial window would leave matches produced by an older matcher stale
	// forever. CVEs that no longer match are replaced with an empty set.
	rematched := false
	if matchAt, _, err := store.SyncState(ctx, "risk-match"); err != nil {
		record(&matchProblem, "match state: "+err.Error())
	} else if matchAt.IsZero() || time.Since(matchAt) >= 24*time.Hour {
		all, err := store.RiskIntelForMatch(ctx)
		if err != nil {
			record(&matchProblem, "rematch load: "+err.Error())
		} else {
			for _, f := range all {
				touched[f.CVEID] = riskCVEMatch{Vendor: f.Vendor, Product: f.Product, CPEs: f.CPEs}
			}
			rematched = true
		}
	}

	var ids []string
	for id := range touched {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	matchFailed := false
	for _, id := range ids {
		m := touched[id]
		matches := idx.match(m.Vendor, m.Product, m.CPEs)
		if err := store.ReplaceRiskCVEMatches(ctx, id, riskMatcherVersion, matches); err != nil {
			record(&matchProblem, "match: "+err.Error())
			matchFailed = true
			break
		}
	}
	if err := syncEPSS(ctx, store); err != nil {
		record(&epssProblem, "EPSS: "+err.Error())
	}
	wakeRiskReviewSweep()

	setSourceState := func(source, problem string) {
		at := now
		if problem != "" {
			at = time.Time{}
		}
		if err := store.SetSyncState(ctx, source, at, problem); err != nil {
			problems = append(problems, source+" state: "+err.Error())
		}
	}
	setSourceState("risk-intel-kev", kevProblem)
	setSourceState("risk-intel-nvd", nvdProblem)
	setSourceState("risk-intel-epss", epssProblem)
	if !rematched || matchFailed {
		if matchProblem != "" {
			setSourceState("risk-match", matchProblem)
		}
	} else {
		setSourceState("risk-match", "")
	}

	msg := strings.Join(problems, "; ")
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	if err := store.SetSyncState(ctx, "risk-intel", now, msg); err != nil {
		return err
	}
	if msg != "" {
		return errors.New(msg)
	}
	return nil
}

// ---- HTTP sources ----

func riskHTTPGet(ctx context.Context, rawURL string, header map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Suncrow/risk-calendar")
	req.Header.Set("Accept", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: riskIntelHTTPTime}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

type kevEntry struct {
	CVEID       string
	Name        string
	Description string
	Vendor      string
	Product     string
	DateAdded   string
	DueDate     string
	Ransomware  string
	Severity    string
	CVSS        float64
}

func fetchKEV(ctx context.Context) ([]kevEntry, error) {
	url := envURL("SUNCROW_KEV_FEED_URL", "https://www.cisa.gov/sites/default/files/feeds/known_exploited_vulnerabilities.json")
	body, err := riskHTTPGet(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	var feed struct {
		Vulnerabilities []struct {
			CVEID             string   `json:"cveID"`
			VendorProject     string   `json:"vendorProject"`
			Product           string   `json:"product"`
			VulnerabilityName string   `json:"vulnerabilityName"`
			ShortDescription  string   `json:"shortDescription"`
			DateAdded         string   `json:"dateAdded"`
			DueDate           string   `json:"dueDate"`
			Ransomware        string   `json:"knownRansomwareCampaignUse"`
			CWEs              []string `json:"cwes"`
		} `json:"vulnerabilities"`
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		return nil, err
	}
	out := make([]kevEntry, 0, len(feed.Vulnerabilities))
	for _, v := range feed.Vulnerabilities {
		if v.CVEID == "" {
			continue
		}
		out = append(out, kevEntry{
			CVEID: v.CVEID, Name: v.VulnerabilityName, Description: v.ShortDescription,
			Vendor: v.VendorProject, Product: v.Product,
			DateAdded: normalizeDate(v.DateAdded), DueDate: normalizeDate(v.DueDate),
			Ransomware: v.Ransomware,
		})
	}
	return out, nil
}

type nvdEntry struct {
	CVEID       string
	Title       string
	Description string
	Vendor      string
	Product     string
	Severity    string
	CVSS        float64
	Published   string
	CPEs        []string
}

func fetchNVD(ctx context.Context, store *db.RiskCalendarStore) ([]nvdEntry, error) {
	base := envURL("SUNCROW_NVD_FEED_URL", "https://services.nvd.nist.gov/rest/json/cves/2.0")
	// NVD keeps its own watermark: a failed page must not advance the window
	// and silently skip CVEs published during the outage.
	last, _, err := store.SyncState(ctx, "risk-intel-nvd")
	if err != nil {
		return nil, err
	}
	start := time.Now().UTC().AddDate(0, 0, -7)
	if !last.IsZero() {
		start = last.Add(-24 * time.Hour)
	}
	if floor := time.Now().UTC().AddDate(0, 0, -30); start.Before(floor) {
		start = floor
	}
	end := time.Now().UTC()
	const layout = "2006-01-02T15:04:05.000"
	key := strings.TrimSpace(os.Getenv("SUNCROW_NVD_API_KEY"))
	header := map[string]string{}
	if key != "" {
		header["apiKey"] = key
	}

	var out []nvdEntry
	for startIndex := 0; ; {
		q := url.Values{}
		q.Set("pubStartDate", start.Format(layout))
		q.Set("pubEndDate", end.Format(layout))
		q.Set("resultsPerPage", strconv.Itoa(nvdPageSize))
		q.Set("startIndex", strconv.Itoa(startIndex))
		body, err := riskHTTPGet(ctx, base+"?"+q.Encode(), header)
		if err != nil {
			return nil, err
		}
		var feed struct {
			TotalResults    int `json:"totalResults"`
			Vulnerabilities []struct {
				CVE struct {
					ID           string `json:"id"`
					Published    string `json:"published"`
					Descriptions []struct {
						Lang  string `json:"lang"`
						Value string `json:"value"`
					} `json:"descriptions"`
					Metrics struct {
						V31 []nvdMetric `json:"cvssMetricV31"`
						V30 []nvdMetric `json:"cvssMetricV30"`
					} `json:"metrics"`
					Configurations []struct {
						Nodes []struct {
							CpeMatch []struct {
								Criteria   string `json:"criteria"`
								Vulnerable bool   `json:"vulnerable"`
							} `json:"cpeMatch"`
						} `json:"nodes"`
					} `json:"configurations"`
				} `json:"cve"`
			} `json:"vulnerabilities"`
		}
		if err := json.Unmarshal(body, &feed); err != nil {
			return nil, err
		}
		for _, item := range feed.Vulnerabilities {
			e := nvdEntry{CVEID: item.CVE.ID, Published: normalizeDate(item.CVE.Published)}
			for _, d := range item.CVE.Descriptions {
				if d.Lang == "en" {
					e.Description = strings.TrimSpace(d.Value)
					break
				}
			}
			e.Title = truncateText(e.Description, 160)
			metrics := item.CVE.Metrics.V31
			if len(metrics) == 0 {
				metrics = item.CVE.Metrics.V30
			}
			if len(metrics) > 0 {
				e.CVSS = metrics[0].CVSSData.BaseScore
				e.Severity = strings.ToLower(metrics[0].CVSSData.BaseSeverity)
			}
			if e.Severity == "" && e.CVSS > 0 {
				e.Severity = severityFromScore(e.CVSS)
			}
			for _, cfg := range item.CVE.Configurations {
				for _, node := range cfg.Nodes {
					for _, m := range node.CpeMatch {
						if m.Vulnerable && strings.HasPrefix(m.Criteria, "cpe:") {
							e.CPEs = append(e.CPEs, m.Criteria)
						}
					}
				}
			}
			e.CPEs = uniqueStrings(e.CPEs)
			if e.Vendor == "" && len(e.CPEs) > 0 {
				e.Vendor, e.Product = cpeVendorProduct(e.CPEs[0])
			}
			out = append(out, e)
		}
		startIndex += nvdPageSize
		if startIndex >= feed.TotalResults || len(feed.Vulnerabilities) == 0 {
			break
		}
		sleep := 6 * time.Second
		if key != "" {
			sleep = 700 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(sleep):
		}
	}
	return out, nil
}

type nvdMetric struct {
	CVSSData struct {
		BaseScore    float64 `json:"baseScore"`
		BaseSeverity string  `json:"baseSeverity"`
	} `json:"cvssData"`
}

func syncEPSS(ctx context.Context, store *db.RiskCalendarStore) error {
	ids, err := store.RiskIntelNeedsEPSS(ctx, 400)
	if err != nil || len(ids) == 0 {
		return err
	}
	base := envURL("SUNCROW_EPSS_FEED_URL", "https://api.first.org/data/v1/epss")
	for i := 0; i < len(ids); i += epssChunk {
		end := i + epssChunk
		if end > len(ids) {
			end = len(ids)
		}
		q := url.Values{}
		q.Set("cve", strings.Join(ids[i:end], ","))
		body, err := riskHTTPGet(ctx, base+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		var feed struct {
			Data []struct {
				CVE        string `json:"cve"`
				EPSS       string `json:"epss"`
				Percentile string `json:"percentile"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &feed); err != nil {
			return err
		}
		for _, d := range feed.Data {
			score, _ := strconv.ParseFloat(d.EPSS, 64)
			pct, _ := strconv.ParseFloat(d.Percentile, 64)
			if err := store.SetRiskCVEEPSS(ctx, d.CVE, score, pct); err != nil {
				return err
			}
		}
		if err := store.MarkRiskEPSSChecked(ctx, ids[i:end]); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil
}

// ---- matching ----

type riskAssetRef struct {
	id        int64
	refID     int64
	companyID int64
	version   string
}

type riskMatchIndex struct {
	byProduct       map[string][]riskAssetRef
	byVendorProduct map[string][]riskAssetRef
}

type riskCVEMatch struct {
	Vendor  string
	Product string
	CPEs    []string
}

func newRiskMatchIndex(assets []db.RiskIntelAsset) *riskMatchIndex {
	idx := &riskMatchIndex{byProduct: map[string][]riskAssetRef{}, byVendorProduct: map[string][]riskAssetRef{}}
	for _, a := range assets {
		refID := a.RefID
		if refID <= 0 {
			refID = a.ID
		}
		ref := riskAssetRef{id: a.ID, refID: refID, companyID: a.CompanyID, version: normVersion(a.Version)}
		seenCPE := map[string]bool{}
		for _, cpe := range a.CPEs {
			vendor, product := cpeVendorProduct(cpe)
			if product == "" {
				continue
			}
			cpeKey := vendor + ":" + product
			if seenCPE[cpeKey] {
				continue
			}
			seenCPE[cpeKey] = true
			idx.byProduct[product] = append(idx.byProduct[product], ref)
			if vendor != "" {
				idx.byVendorProduct[cpeKey] = append(idx.byVendorProduct[cpeKey], ref)
			}
		}
		products := []string{a.Product, a.AppName, a.WebServer, a.ServiceName}
		products = append(products, a.Tech...)
		seenToken := map[string]bool{}
		for _, p := range products {
			for _, tok := range productTokens(p) {
				if seenToken[tok] {
					continue
				}
				seenToken[tok] = true
				idx.byProduct[tok] = append(idx.byProduct[tok], ref)
			}
		}
	}
	return idx
}

func (idx *riskMatchIndex) match(vendor, product string, cpes []string) []db.RiskIntelMatch {
	found := map[int64]*riskMatchHit{}
	add := func(ref riskAssetRef, reason string) {
		hit := found[ref.refID]
		if hit == nil {
			hit = &riskMatchHit{ref: ref, reasons: map[string]bool{}}
			found[ref.refID] = hit
		}
		hit.reasons[reason] = true
	}
	for _, cpe := range cpes {
		v, p := cpeVendorProduct(cpe)
		if p == "" {
			continue
		}
		refs := idx.byVendorProduct[v+":"+p]
		if len(refs) == 0 {
			refs = idx.byProduct[p]
		}
		version := cpeVersion(cpe)
		for _, ref := range refs {
			if version != "" && ref.version != "" && !versionsCompatible(ref.version, version) {
				continue
			}
			reason := "cpe_vendor_product_wildcard"
			if version != "" && version != "*" && version != "-" {
				reason = "cpe_exact_version"
			} else if v == "" {
				reason = "cpe_product_wildcard"
			}
			add(ref, reason)
		}
	}
	if len(found) == 0 {
		// The product-name fallback is fuzzy, so keep the CVE's version
		// constraint when the feed supplied one. KEV entries use "*" and still
		// match broadly.
		var cveVersions []string
		for _, cpe := range cpes {
			if v := cpeVersion(cpe); v != "" {
				cveVersions = append(cveVersions, v)
			}
		}
		for _, tok := range productTokens(product) {
			refs := idx.byProduct[tok]
			if len(refs) == 0 {
				continue
			}
			if vendor != "" {
				if strong := idx.byVendorProduct[normKey(vendor)+":"+tok]; len(strong) > 0 {
					refs = strong
				}
			}
			for _, ref := range refs {
				if len(cveVersions) > 0 && ref.version != "" && !versionMatchesAny(ref.version, cveVersions) {
					continue
				}
				add(ref, "product_token_fallback")
			}
		}
	}
	matches := make([]db.RiskIntelMatch, 0, len(found))
	for _, hit := range found {
		reasons := make([]string, 0, len(hit.reasons))
		for reason := range hit.reasons {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		matches = append(matches, db.RiskIntelMatch{
			AssetRefID: hit.ref.refID,
			AssetID:    hit.ref.id,
			CompanyID:  hit.ref.companyID,
			Reasons:    reasons,
		})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].AssetID == matches[j].AssetID {
			return matches[i].AssetRefID < matches[j].AssetRefID
		}
		return matches[i].AssetID < matches[j].AssetID
	})
	return matches
}

type riskMatchHit struct {
	ref     riskAssetRef
	reasons map[string]bool
}

func versionMatchesAny(assetVersion string, cveVersions []string) bool {
	for _, v := range cveVersions {
		if versionsCompatible(assetVersion, v) {
			return true
		}
	}
	return false
}

func (idx *riskMatchIndex) cpesForVendorProduct(vendor, product string) []string {
	if vendor == "" || product == "" {
		return nil
	}
	return []string{"cpe:2.3:a:" + normKey(vendor) + ":" + normKey(product) + ":*:*:*:*:*:*:*"}
}

func cpeVendorProduct(cpe string) (string, string) {
	cpe = strings.TrimSpace(cpe)
	if strings.HasPrefix(cpe, "cpe:2.3:") {
		parts := strings.Split(cpe, ":")
		if len(parts) >= 5 {
			return normKey(parts[3]), normKey(parts[4])
		}
		return "", ""
	}
	if strings.HasPrefix(cpe, "cpe:/") {
		parts := strings.Split(strings.TrimPrefix(cpe, "cpe:/"), ":")
		if len(parts) >= 3 {
			return normKey(parts[1]), normKey(parts[2])
		}
	}
	return "", ""
}

func cpeVersion(cpe string) string {
	if strings.HasPrefix(cpe, "cpe:2.3:") {
		parts := strings.Split(cpe, ":")
		if len(parts) >= 6 {
			return normVersion(parts[5])
		}
	}
	if strings.HasPrefix(cpe, "cpe:/") {
		parts := strings.Split(strings.TrimPrefix(cpe, "cpe:/"), ":")
		if len(parts) >= 4 {
			return normVersion(parts[3])
		}
	}
	return ""
}

func versionsCompatible(asset, cve string) bool {
	if asset == "" || cve == "" || cve == "*" || cve == "-" {
		return true
	}
	return strings.HasPrefix(asset, cve) || strings.HasPrefix(cve, asset)
}

func normKey(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func normVersion(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "v")
	if s == "*" || s == "-" {
		return ""
	}
	return s
}

func productTokens(s string) []string {
	key := normKey(s)
	if key == "" {
		return nil
	}
	var out []string
	if len(key) >= 4 {
		out = append(out, key)
	}
	for _, tok := range strings.Split(key, "-") {
		if len(tok) >= 4 {
			out = append(out, tok)
		}
	}
	return uniqueStrings(out)
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func normalizeDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func truncateText(s string, n int) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "\uFFFD")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

func severityFromScore(score float64) string {
	switch {
	case score >= 9:
		return "critical"
	case score >= 7:
		return "high"
	case score >= 4:
		return "medium"
	default:
		return "low"
	}
}
