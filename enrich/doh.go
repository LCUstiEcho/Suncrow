package enrich

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// resolverPlaceholderEnv overrides the DNS-over-HTTPS endpoint used when the
// system resolver only returns relay placeholder addresses. Set it to "off" to
// disable the fallback.
const resolverPlaceholderEnv = "SUNCROW_DOH_RESOLVER"

const (
	defaultDoHResolver = "https://dns.alidns.com/resolve"
	dohTimeout         = 8 * time.Second
	dohBodyLimit       = 256 << 10
)

type dohResponse struct {
	Status int `json:"Status"`
	Answer []struct {
		Type int    `json:"type"`
		Data string `json:"data"`
	} `json:"Answer"`
}

// resolveDoH asks a JSON DoH endpoint for A/AAAA records. It is only called
// after the system resolver returned fake-IP placeholders, so normal
// resolution keeps its existing cost and behaviour. A proxy or TUN that
// hijacks UDP/53 usually leaves HTTPS alone, which makes this the reliable way
// to recover the real address in those environments.
func (e *Engine) resolveDoH(host string) []string {
	if e == nil {
		return nil
	}
	base := strings.TrimSpace(e.dohBase)
	if base == "" || strings.EqualFold(base, "off") {
		return nil
	}
	client := e.intelClient
	if client == nil {
		client = &http.Client{Timeout: dohTimeout}
	}
	out := make([]string, 0, 4)
	for _, qtype := range []string{"A", "AAAA"} {
		values := url.Values{}
		values.Set("name", host)
		values.Set("type", qtype)
		endpoint := base
		if strings.Contains(endpoint, "?") {
			endpoint += "&" + values.Encode()
		} else {
			endpoint += "?" + values.Encode()
		}
		ctx, cancel := context.WithTimeout(context.Background(), dohTimeout)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("Accept", "application/dns-json")
		req.Header.Set("User-Agent", "Suncrow asset-intel")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, dohBodyLimit))
		resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		var doc dohResponse
		if json.Unmarshal(body, &doc) != nil || doc.Status != 0 {
			continue
		}
		for _, answer := range doc.Answer {
			if answer.Type != 1 && answer.Type != 28 {
				continue
			}
			ip := strings.TrimSpace(answer.Data)
			if net.ParseIP(ip) == nil || db.IsFakeResolverIP(ip) || containsString(out, ip) {
				continue
			}
			out = append(out, ip)
		}
	}
	return out
}

// filterFakeIPs removes relay placeholders from a resolved address list.
func filterFakeIPs(values []string) ([]string, int) {
	if len(values) == 0 {
		return values, 0
	}
	out := make([]string, 0, len(values))
	removed := 0
	for _, value := range values {
		if db.IsFakeResolverIP(value) {
			removed++
			continue
		}
		out = append(out, value)
	}
	return out, removed
}

// filterFakeDNSRecords drops A/AAAA records answered with a placeholder.
func filterFakeDNSRecords(records []db.AssetDNSRecord) ([]db.AssetDNSRecord, int) {
	if len(records) == 0 {
		return records, 0
	}
	out := make([]db.AssetDNSRecord, 0, len(records))
	removed := 0
	for _, record := range records {
		if (record.RecordType == "A" || record.RecordType == "AAAA") && db.IsFakeResolverIP(record.Value) {
			removed++
			continue
		}
		out = append(out, record)
	}
	return out, removed
}
