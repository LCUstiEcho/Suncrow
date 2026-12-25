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
	nvdDetailBatchSize = 100
	nvdEnrichLimit     = 1000
	epssChunk          = 100
	riskMatcherVersion = "risk-matcher-v4"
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
			rules := v.MatchRules
			err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
				CVEID: v.CVEID, Title: v.Title, Description: v.Description,
				Vendor: v.Vendor, Product: v.Product, Severity: v.Severity,
				CVSS: v.CVSS, DisclosedAt: v.Published, CPEs: v.CPEs,
				MatchRules: &rules, Source: "nvd",
			})
			if err != nil {
				record(&nvdProblem, "NVD upsert: "+err.Error())
				continue
			}
			touched[v.CVEID] = riskCVEMatch{
				Vendor: v.Vendor, Product: v.Product, CPEs: v.CPEs, MatchRules: rules,
			}
		}
	}

	// CISA KEV carries no CVSS or severity. Older KEV entries therefore never
	// receive a score unless we look them up in NVD explicitly; without this
	// pass every historic KEV match shows an unknown severity and CVSS 0.
	if enrichIDs, err := store.RiskIntelKEVNeedsCVSS(ctx, nvdEnrichLimit); err != nil {
		record(&nvdProblem, "NVD enrichment candidates: "+err.Error())
	} else if len(enrichIDs) > 0 {
		enriched, err := fetchNVDByCVEIDs(ctx, enrichIDs)
		if err != nil {
			record(&nvdProblem, "NVD enrichment: "+err.Error())
		}
		for _, v := range enriched {
			if v.CVSS <= 0 && v.Severity == "" {
				continue
			}
			rules := v.MatchRules
			if err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
				CVEID: v.CVEID, Severity: v.Severity, CVSS: v.CVSS,
				DisclosedAt: v.Published, CPEs: v.CPEs, MatchRules: &rules, Source: "nvd",
			}); err != nil {
				record(&nvdProblem, "NVD enrichment upsert: "+err.Error())
				continue
			}
			prev := touched[v.CVEID]
			vendor := prev.Vendor
			if vendor == "" {
				vendor = v.Vendor
			}
			product := prev.Product
			if product == "" {
				product = v.Product
			}
			touched[v.CVEID] = riskCVEMatch{
				Vendor: vendor, Product: product,
				CPEs:       uniqueStrings(append(append([]string{}, prev.CPEs...), v.CPEs...)),
				MatchRules: rules,
			}
		}
	}

	// Older rows only stored flattened CPEs, which cannot reconstruct NVD
	// version ranges or boolean configuration logic. Backfill a bounded batch
	// of complete NVD details before the first v4 rematch. Rows not yet
	// backfilled keep their previous matches instead of being cleared from
	// incomplete evidence.
	if ruleIDs, err := store.RiskIntelNeedsMatchRules(ctx, nvdEnrichLimit); err != nil {
		record(&nvdProblem, "NVD rule backfill candidates: "+err.Error())
	} else if len(ruleIDs) > 0 {
		backfilled, err := fetchNVDByCVEIDs(ctx, ruleIDs)
		if err != nil {
			record(&nvdProblem, "NVD rule backfill: "+err.Error())
		}
		for _, v := range backfilled {
			rules := v.MatchRules
			if err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
				CVEID: v.CVEID, DisclosedAt: v.Published, CPEs: v.CPEs,
				MatchRules: &rules, Source: "nvd",
			}); err != nil {
				record(&nvdProblem, "NVD rule backfill upsert: "+err.Error())
				continue
			}
			prev := touched[v.CVEID]
			vendor := prev.Vendor
			if vendor == "" {
				vendor = v.Vendor
			}
			product := prev.Product
			if product == "" {
				product = v.Product
			}
			touched[v.CVEID] = riskCVEMatch{
				Vendor: vendor, Product: product,
				CPEs:       uniqueStrings(append(append([]string{}, prev.CPEs...), v.CPEs...)),
				MatchRules: rules,
			}
		}
	}

	// Once a day, or after a matcher upgrade, rematch every stored CVE against
	// the current inventory. A partial window would leave matches produced by
	// an older matcher stale forever. CVEs that no longer match are replaced
	// with an empty set. The state key is versioned so a new matcher triggers
	// exactly one immediate full pass after deployment.
	rematched := false
	matchStateSource := "risk-match:" + riskMatcherVersion
	if matchAt, _, err := store.SyncState(ctx, matchStateSource); err != nil {
		record(&matchProblem, "match state: "+err.Error())
	} else if matchAt.IsZero() || time.Since(matchAt) >= 24*time.Hour {
		all, err := store.RiskIntelForMatch(ctx)
		if err != nil {
			record(&matchProblem, "rematch load: "+err.Error())
		} else {
			for _, f := range all {
				touched[f.CVEID] = riskCVEMatch{
					Vendor: f.Vendor, Product: f.Product, CPEs: f.CPEs, MatchRules: f.MatchRules,
				}
			}
			rematched = true
		}
	}

	var ids []string
	for id := range touched {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	ruleStates, err := store.RiskIntelRuleStates(ctx, ids)
	matchFailed := false
	if err != nil {
		record(&matchProblem, "match rule state: "+err.Error())
		ruleStates = map[string]db.RiskCVEFingerprint{}
		matchFailed = true
	}
	for _, id := range ids {
		if matchFailed {
			break
		}
		m := touched[id]
		if m.MatchRules.SchemaVersion == 0 {
			state := ruleStates[id]
			if state.MatchRulesPresent {
				m.MatchRules = state.MatchRules
				if m.MatchRules.SchemaVersion != riskMatchRulesSchemaVersion {
					continue
				}
			} else if sourceHasRiskIntel(state.Source, "nvd") {
				// The old NVD detail does not contain enough information for
				// v4. Preserve its previous result until backfill completes.
				continue
			}
		}
		matches := idx.match(m.Vendor, m.Product, m.CPEs, m.MatchRules)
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
			setSourceState(matchStateSource, matchProblem)
		}
	} else {
		setSourceState(matchStateSource, "")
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
	MatchRules  db.RiskMatchRuleSet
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
	header := nvdRequestHeader()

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
		entries, total, err := parseNVDFeed(body)
		if err != nil {
			return nil, err
		}
		out = append(out, entries...)
		startIndex += nvdPageSize
		if startIndex >= total || len(entries) == 0 {
			break
		}
		sleep := 6 * time.Second
		if len(header) > 0 {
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

// fetchNVDByCVEIDs looks up specific CVE records (up to nvdDetailBatchSize per
// request) so KEV entries can receive CVSS, severity and CPEs from NVD.
func fetchNVDByCVEIDs(ctx context.Context, ids []string) ([]nvdEntry, error) {
	base := envURL("SUNCROW_NVD_FEED_URL", "https://services.nvd.nist.gov/rest/json/cves/2.0")
	header := nvdRequestHeader()
	var out []nvdEntry
	for start := 0; start < len(ids); start += nvdDetailBatchSize {
		end := start + nvdDetailBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		q := url.Values{}
		q.Set("cveIds", strings.Join(ids[start:end], ","))
		body, err := riskHTTPGet(ctx, base+"?"+q.Encode(), header)
		if err != nil {
			return out, err
		}
		entries, _, err := parseNVDFeed(body)
		if err != nil {
			return out, err
		}
		out = append(out, entries...)
		if end < len(ids) {
			sleep := 6 * time.Second
			if len(header) > 0 {
				sleep = 700 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(sleep):
			}
		}
	}
	return out, nil
}

type nvdResponse struct {
	TotalResults    int `json:"totalResults"`
	Vulnerabilities []struct {
		CVE nvdCVE `json:"cve"`
	} `json:"vulnerabilities"`
}

type nvdCVE struct {
	ID           string `json:"id"`
	Published    string `json:"published"`
	Descriptions []struct {
		Lang  string `json:"lang"`
		Value string `json:"value"`
	} `json:"descriptions"`
	Metrics struct {
		V40 []nvdMetric   `json:"cvssMetricV40"`
		V31 []nvdMetric   `json:"cvssMetricV31"`
		V30 []nvdMetric   `json:"cvssMetricV30"`
		V2  []nvdMetricV2 `json:"cvssMetricV2"`
	} `json:"metrics"`
	Configurations []nvdConfiguration `json:"configurations"`
}

type nvdConfiguration struct {
	Operator string    `json:"operator"`
	Negate   bool      `json:"negate"`
	Nodes    []nvdNode `json:"nodes"`
}

type nvdNode struct {
	Operator string        `json:"operator"`
	Negate   bool          `json:"negate"`
	CPEMatch []nvdCPEMatch `json:"cpeMatch"`
}

type nvdCPEMatch struct {
	MatchCriteriaID  string `json:"matchCriteriaId"`
	Criteria         string `json:"criteria"`
	Vulnerable       bool   `json:"vulnerable"`
	VersionStartIncl string `json:"versionStartIncluding"`
	VersionStartExcl string `json:"versionStartExcluding"`
	VersionEndIncl   string `json:"versionEndIncluding"`
	VersionEndExcl   string `json:"versionEndExcluding"`
}

type nvdMetric struct {
	CVSSData struct {
		BaseScore    float64 `json:"baseScore"`
		BaseSeverity string  `json:"baseSeverity"`
	} `json:"cvssData"`
}

type nvdMetricV2 struct {
	CVSSData struct {
		BaseScore float64 `json:"baseScore"`
	} `json:"cvssData"`
	BaseSeverity string `json:"baseSeverity"`
}

func nvdRequestHeader() map[string]string {
	header := map[string]string{}
	if key := strings.TrimSpace(os.Getenv("SUNCROW_NVD_API_KEY")); key != "" {
		header["apiKey"] = key
	}
	return header
}

func parseNVDFeed(body []byte) ([]nvdEntry, int, error) {
	var feed nvdResponse
	if err := json.Unmarshal(body, &feed); err != nil {
		return nil, 0, err
	}
	out := make([]nvdEntry, 0, len(feed.Vulnerabilities))
	for _, item := range feed.Vulnerabilities {
		e := nvdEntry{CVEID: item.CVE.ID, Published: normalizeDate(item.CVE.Published)}
		for _, d := range item.CVE.Descriptions {
			if d.Lang == "en" {
				e.Description = strings.TrimSpace(d.Value)
				break
			}
		}
		e.Title = truncateText(e.Description, 160)
		switch {
		case len(item.CVE.Metrics.V31) > 0:
			e.CVSS = item.CVE.Metrics.V31[0].CVSSData.BaseScore
			e.Severity = strings.ToLower(item.CVE.Metrics.V31[0].CVSSData.BaseSeverity)
		case len(item.CVE.Metrics.V30) > 0:
			e.CVSS = item.CVE.Metrics.V30[0].CVSSData.BaseScore
			e.Severity = strings.ToLower(item.CVE.Metrics.V30[0].CVSSData.BaseSeverity)
		case len(item.CVE.Metrics.V40) > 0:
			e.CVSS = item.CVE.Metrics.V40[0].CVSSData.BaseScore
			e.Severity = strings.ToLower(item.CVE.Metrics.V40[0].CVSSData.BaseSeverity)
		case len(item.CVE.Metrics.V2) > 0:
			e.CVSS = item.CVE.Metrics.V2[0].CVSSData.BaseScore
			e.Severity = strings.ToLower(item.CVE.Metrics.V2[0].BaseSeverity)
		}
		if e.Severity == "" && e.CVSS > 0 {
			e.Severity = severityFromScore(e.CVSS)
		}
		rules, err := buildRiskMatchRules(item.CVE.Configurations)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", item.CVE.ID, err)
		}
		e.MatchRules = rules
		for _, cfg := range rules.Configurations {
			for _, node := range cfg.Nodes {
				for _, criterion := range node.Criteria {
					if criterion.Vulnerable {
						e.CPEs = append(e.CPEs, criterion.CPE)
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
	return out, feed.TotalResults, nil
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
	cpeByVendorProduct map[string][]riskAssetRef
	cpeByProduct       map[string][]riskAssetRef
	fieldByToken       map[string][]riskAssetRef
	fieldsByRef        map[int64][][]string
	assetByRef         map[int64]db.RiskIntelAsset
}

type riskCVEMatch struct {
	Vendor     string
	Product    string
	CPEs       []string
	MatchRules db.RiskMatchRuleSet
}

// riskGenericProductTokens are words that show up in marketing/cloud/tech
// fingerprints but do not identify a single product. Matching them as bare
// product tokens linked unrelated assets to CVEs (for example "manager" in
// "Google Tag Manager" matching "Catalyst SD-WAN Manager", or "azure" on a
// site using Azure Front Door matching "Azure API Management").
var riskGenericProductTokens = map[string]bool{
	"advertising": true, "agent": true, "all": true, "amazon": true,
	"analytics": true, "android": true, "api": true, "app": true,
	"application": true, "aws": true, "azure": true, "cdn": true,
	"apache": true, "center": true, "cisco": true, "client": true, "cloud": true,
	"cms":       true,
	"component": true, "console": true, "control": true, "core": true,
	"data": true, "database": true, "door": true, "edition": true,
	"edge": true, "engine": true, "enterprise": true, "facebook": true, "framework": true,
	"front": true, "gateway": true, "google": true, "ibm": true,
	"http": true, "insight": true, "ios": true, "kernel": true, "library": true,
	"linkedin": true, "linux": true, "macos": true, "management": true,
	"mail": true, "manager": true, "meta": true, "microsoft": true, "module": true,
	"network": true, "office": true, "oracle": true, "panel": true,
	"pixel": true, "platform": true, "plugin": true, "portal": true,
	"professional": true, "proxy": true, "reddit": true, "server": true,
	"runtime": true, "service": true, "services": true, "software": true, "standard": true,
	"studio": true, "suite": true, "system": true, "systems": true,
	"tag": true, "tools": true, "tool": true, "twitter": true,
	"unix": true, "web": true, "webmail": true, "windows": true,
}

func isNumericToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func riskTokens(s string) []string {
	key := normKey(s)
	if key == "" {
		return nil
	}
	return strings.Split(key, "-")
}

func stripParenthetical(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func riskParentheticalAliases(s string) []string {
	var aliases []string
	var buf strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(':
			if depth > 0 {
				buf.WriteRune(r)
			}
			depth++
		case ')':
			if depth == 1 {
				if alias := normKey(buf.String()); alias != "" {
					aliases = append(aliases, alias)
				}
				buf.Reset()
			} else if depth > 1 {
				buf.WriteRune(r)
			}
			if depth > 0 {
				depth--
			}
		default:
			if depth > 0 {
				buf.WriteRune(r)
			}
		}
	}
	return uniqueStrings(aliases)
}

func riskFieldKeys(s string) []string {
	full := normKey(s)
	base := normKey(stripParenthetical(s))
	keys := make([]string, 0, 2)
	if full != "" {
		keys = append(keys, full)
	}
	if base != "" && base != full {
		keys = append(keys, base)
	}
	return uniqueStrings(keys)
}

func riskPhraseIsStrong(key string) bool {
	tokens := strings.Split(key, "-")
	if len(tokens) == 0 {
		return false
	}
	hasDistinctiveToken := false
	for _, tok := range tokens {
		if tok == "" {
			return false
		}
		if !isNumericToken(tok) && len([]rune(tok)) >= 2 && !riskGenericProductTokens[tok] {
			hasDistinctiveToken = true
		}
	}
	return hasDistinctiveToken
}

// riskProductPhrases returns only phrase-level fallbacks. Short parenthetical
// aliases such as APIM, CSA and IIS are included, while single generic words
// and phrases made entirely from generic words such as web server, edge,
// webmail or cms are rejected before any vendor combination is built. A
// multi-word phrase must contain at least one distinctive product token.
func riskProductPhrases(vendor, product string) []string {
	vendorKey := normKey(vendor)
	var out []string
	appendKey := func(key string) {
		if riskPhraseIsStrong(key) {
			out = append(out, key)
		}
	}
	for _, key := range riskFieldKeys(product) {
		if !riskPhraseIsStrong(key) {
			continue
		}
		appendKey(key)
		if vendorKey == "" {
			continue
		}
		if strings.HasPrefix(key, vendorKey+"-") {
			appendKey(strings.TrimPrefix(key, vendorKey+"-"))
		} else if key != vendorKey {
			appendKey(vendorKey + "-" + key)
		}
	}
	for _, alias := range riskParentheticalAliases(product) {
		appendKey(alias)
	}
	return uniqueStrings(out)
}

func (idx *riskMatchIndex) refHasPhrase(refID int64, phrase []string) bool {
	for _, field := range idx.fieldsByRef[refID] {
		if len(field) < len(phrase) {
			continue
		}
		for start := 0; start <= len(field)-len(phrase); start++ {
			matched := true
			for offset := range phrase {
				if field[start+offset] != phrase[offset] {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
		}
	}
	return false
}

func (idx *riskMatchIndex) refsForPhrase(phrase string) []riskAssetRef {
	parts := strings.Split(phrase, "-")
	if len(parts) == 0 {
		return nil
	}
	var smallest []riskAssetRef
	for _, part := range parts {
		refs := idx.fieldByToken[part]
		if len(refs) == 0 {
			return nil
		}
		if smallest == nil || len(refs) < len(smallest) {
			smallest = refs
		}
	}
	out := make([]riskAssetRef, 0, len(smallest))
	for _, ref := range smallest {
		if idx.refHasPhrase(ref.refID, parts) {
			out = append(out, ref)
		}
	}
	return out
}

func newRiskMatchIndex(assets []db.RiskIntelAsset) *riskMatchIndex {
	idx := &riskMatchIndex{
		cpeByVendorProduct: map[string][]riskAssetRef{},
		cpeByProduct:       map[string][]riskAssetRef{},
		fieldByToken:       map[string][]riskAssetRef{},
		fieldsByRef:        map[int64][][]string{},
		assetByRef:         map[int64]db.RiskIntelAsset{},
	}
	for _, a := range assets {
		refID := a.RefID
		if refID <= 0 {
			refID = a.ID
		}
		ref := riskAssetRef{id: a.ID, refID: refID, companyID: a.CompanyID, version: normVersion(a.Version)}
		idx.assetByRef[refID] = a
		seenCPE := map[string]bool{}
		seenCPEProduct := map[string]bool{}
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
			if !seenCPEProduct[product] {
				seenCPEProduct[product] = true
				idx.cpeByProduct[product] = append(idx.cpeByProduct[product], ref)
			}
			if vendor != "" {
				idx.cpeByVendorProduct[cpeKey] = append(idx.cpeByVendorProduct[cpeKey], ref)
			}
		}
		products := []string{a.Product, a.AppName, a.WebServer, a.ServiceName}
		products = append(products, a.Tech...)
		seenToken := map[string]bool{}
		seenField := map[string]bool{}
		for _, p := range products {
			tokens := riskTokens(p)
			if len(tokens) == 0 {
				continue
			}
			signature := strings.Join(tokens, "-")
			if !seenField[signature] {
				seenField[signature] = true
				idx.fieldsByRef[refID] = append(idx.fieldsByRef[refID], tokens)
			}
			for _, tok := range tokens {
				if len([]rune(tok)) < 2 || seenToken[tok] {
					continue
				}
				seenToken[tok] = true
				idx.fieldByToken[tok] = append(idx.fieldByToken[tok], ref)
			}
		}
	}
	return idx
}

func (idx *riskMatchIndex) match(vendor, product string, cpes []string, rules db.RiskMatchRuleSet) []db.RiskIntelMatch {
	if rules.SchemaVersion > 0 {
		if rules.SchemaVersion != riskMatchRulesSchemaVersion {
			return []db.RiskIntelMatch{}
		}
		return idx.matchRules(rules)
	}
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
		refs := idx.cpeByVendorProduct[v+":"+p]
		if len(refs) == 0 {
			refs = idx.cpeByProduct[p]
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
		// The product-name fallback is phrase based: the product (or its
		// parenthetical alias) must appear as a complete contiguous phrase in
		// one asset fingerprint field. Generic single words are never enough,
		// which prevents "manager" in "Google Tag Manager" from matching
		// "Catalyst SD-WAN Manager" and "azure" on a CDN from matching every
		// Azure product. Keep the CVE's version constraint when supplied.
		var cveVersions []string
		for _, cpe := range cpes {
			if v := cpeVersion(cpe); v != "" {
				cveVersions = append(cveVersions, v)
			}
		}
		versionOK := func(ref riskAssetRef) bool {
			if len(cveVersions) == 0 || ref.version == "" {
				return true
			}
			return versionMatchesAny(ref.version, cveVersions)
		}
		for _, phrase := range riskProductPhrases(vendor, product) {
			for _, ref := range idx.refsForPhrase(phrase) {
				if versionOK(ref) {
					add(ref, "product_name_fingerprint")
				}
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
	sortRiskMatches(matches)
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
	return compareRiskVersions(asset, cve) == 0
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

func sourceHasRiskIntel(source, want string) bool {
	for _, item := range strings.Split(source, ",") {
		if strings.EqualFold(strings.TrimSpace(item), want) {
			return true
		}
	}
	return false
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
