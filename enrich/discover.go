package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	discoveryBodyLimit = 16 << 20
	discoveryHostLimit = 2000
	certSpotterPages   = 3
)

type discoveryHost struct {
	Host         string
	RecordType   string
	RecordValues []string
	SourceKind   string
	SourceRef    string
	Engine       string
	ExternalID   string
	ObservedAt   *time.Time
	Metadata     map[string]any
}

type certSpotterIssuance struct {
	ID        json.RawMessage `json:"id"`
	DNSNames  []string        `json:"dns_names"`
	NotBefore *time.Time      `json:"not_before"`
	NotAfter  *time.Time      `json:"not_after"`
	Revoked   bool            `json:"revoked"`
}

// doDiscovery runs the two keyless external indexes used for passive asset
// discovery. It never probes the target, and partial success is kept: a CT
// outage must not discard passive DNS results (or vice versa).
func (e *Engine) doDiscovery(id int64, root string) (string, error) {
	if e == nil || e.as == nil || id <= 0 {
		return "disabled", nil
	}
	root = normalizeDiscoveryRoot(root)
	if root == "" {
		return "skipped", nil
	}

	ctHosts, ctErr := e.collectCertificateTransparency(root)
	pdnsHosts, pdnsErr := e.collectPassiveDNS(root)
	if ctErr != nil {
		slog.Warn("[discovery] certificate transparency failed", "root", root, "err", ctErr)
	}
	if pdnsErr != nil {
		slog.Warn("[discovery] passive DNS failed", "root", root, "err", pdnsErr)
	}

	processed := 0
	for _, group := range [][]discoveryHost{ctHosts, pdnsHosts} {
		for _, host := range group {
			if err := e.persistDiscoveredHost(host); err != nil {
				slog.Warn("[discovery] persist host failed", "root", root, "host", host.Host, "err", err)
				continue
			}
			processed++
		}
	}
	if ctErr != nil || pdnsErr != nil {
		return "", errors.Join(ctErr, pdnsErr)
	}
	if processed == 0 {
		return "empty", nil
	}
	slog.Info("[discovery] external assets collected",
		"root", root, "ct", len(ctHosts), "passive_dns", len(pdnsHosts), "persisted", processed)
	return "done", nil
}

func (e *Engine) persistDiscoveredHost(host discoveryHost) error {
	if e == nil || e.as == nil || strings.TrimSpace(host.Host) == "" {
		return nil
	}
	store := e.as.WithSource(db.AssetProvenanceInput{
		SourceKind:       host.SourceKind,
		SourceRef:        host.SourceRef,
		Engine:           host.Engine,
		ExternalID:       host.ExternalID,
		SourceObservedAt: host.ObservedAt,
		Confidence:       "observed",
		Metadata:         host.Metadata,
	})
	_, err := store.UpsertSubdomain(db.UpsertSubdomainReq{
		Domain:      host.Host,
		RecordType:  host.RecordType,
		RecordValue: host.RecordValues,
	})
	return err
}

func (e *Engine) collectCertificateTransparency(root string) ([]discoveryHost, error) {
	base := strings.TrimSpace(e.ctBase)
	if base == "" {
		base = "https://api.certspotter.com/v1/issuances"
	}
	client := e.intelClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	cursor := ""
	byHost := map[string]discoveryHost{}
	for page := 0; page < certSpotterPages; page++ {
		values := url.Values{}
		values.Set("domain", root)
		values.Set("include_subdomains", "true")
		values.Set("expand", "dns_names")
		if cursor != "" {
			values.Set("after", cursor)
		}
		endpoint := base
		if strings.Contains(endpoint, "?") {
			endpoint += "&" + values.Encode()
		} else {
			endpoint += "?" + values.Encode()
		}
		e.waitDiscovery()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
		if err != nil {
			return mapValues(byHost), err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Suncrow asset-intel")
		if token := strings.TrimSpace(os.Getenv("SUNCROW_CERTSPOTTER_TOKEN")); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return mapValues(byHost), err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, discoveryBodyLimit))
		resp.Body.Close()
		if readErr != nil {
			return mapValues(byHost), readErr
		}
		if resp.StatusCode != http.StatusOK {
			return mapValues(byHost), fmt.Errorf("cert spotter HTTP %d: %s", resp.StatusCode, compactBody(body))
		}
		var rows []certSpotterIssuance
		if err := json.Unmarshal(body, &rows); err != nil {
			return mapValues(byHost), fmt.Errorf("decode cert spotter: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			externalID := discoveryRawID(row.ID)
			for _, raw := range row.DNSNames {
				host := discoverySubdomain(raw, root)
				if host == "" {
					continue
				}
				next := discoveryHost{
					Host:       host,
					SourceKind: db.AssetSourceCT,
					SourceRef:  "certificate-transparency:certspotter",
					Engine:     "certspotter",
					ExternalID: externalID,
					ObservedAt: row.NotBefore,
					Metadata: map[string]any{
						"certificate_id": externalID,
						"not_before":     formatDiscoveryTime(row.NotBefore),
						"not_after":      formatDiscoveryTime(row.NotAfter),
						"revoked":        row.Revoked,
					},
				}
				if prev, ok := byHost[host]; !ok || newerIssuance(next, prev) {
					byHost[host] = next
				}
			}
		}
		lastID := discoveryRawID(rows[len(rows)-1].ID)
		if lastID == "" || lastID == cursor {
			break
		}
		cursor = lastID
		if len(byHost) >= discoveryHostLimit {
			break
		}
	}
	return limitDiscoveryHosts(mapValues(byHost)), nil
}

func (e *Engine) collectPassiveDNS(root string) ([]discoveryHost, error) {
	base := strings.TrimSpace(e.pdnsBase)
	if base == "" {
		base = "https://api.hackertarget.com/hostsearch/"
	}
	endpoint := base
	if strings.Contains(endpoint, "?") {
		endpoint += "&q=" + url.QueryEscape(root)
	} else {
		endpoint += "?q=" + url.QueryEscape(root)
	}
	client := e.intelClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	e.waitDiscovery()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("User-Agent", "Suncrow asset-intel")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, discoveryBodyLimit))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(body))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("passive DNS HTTP %d: %s", resp.StatusCode, compactBody(body))
	}
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "error") || strings.Contains(lower, "api count exceeded") {
		return nil, fmt.Errorf("passive DNS: %s", compactBody(body))
	}

	byHost := map[string]*discoveryHost{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Split(strings.TrimSpace(line), ",")
		if len(fields) < 2 {
			continue
		}
		host := discoverySubdomain(fields[0], root)
		ip := strings.TrimSpace(fields[1])
		if host == "" || net.ParseIP(ip) == nil {
			continue
		}
		recordType := "A"
		if strings.Contains(ip, ":") {
			recordType = "AAAA"
		}
		item := byHost[host]
		if item == nil {
			item = &discoveryHost{
				Host:       host,
				RecordType: recordType,
				SourceKind: db.AssetSourcePassiveDNS,
				SourceRef:  "passive-dns:hackertarget",
				Engine:     "hackertarget",
				ExternalID: host,
				Metadata:   map[string]any{"provider": "hackertarget"},
			}
			byHost[host] = item
		}
		if !containsString(item.RecordValues, ip) {
			item.RecordValues = append(item.RecordValues, ip)
		}
	}
	out := make([]discoveryHost, 0, len(byHost))
	for _, item := range byHost {
		sort.Strings(item.RecordValues)
		item.Metadata["addresses"] = append([]string(nil), item.RecordValues...)
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return limitDiscoveryHosts(out), nil
}

func (e *Engine) waitDiscovery() {
	e.discoveryMu.Lock()
	defer e.discoveryMu.Unlock()
	if wait := time.Until(e.discoveryNext); wait > 0 {
		time.Sleep(wait)
	}
	e.discoveryNext = time.Now().Add(time.Second)
}

func discoverySubdomain(raw, root string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimPrefix(name, "*.")
	name = strings.TrimSuffix(name, ".")
	if name == "" || name == root || !strings.HasSuffix(name, "."+root) {
		return ""
	}
	normalized, err := db.NormalizeAssetDomain(name)
	if err != nil || normalized == root {
		return ""
	}
	return normalized
}

func normalizeDiscoveryRoot(raw string) string {
	raw = strings.TrimSpace(strings.TrimSuffix(raw, "."))
	if raw == "" {
		return ""
	}
	root, _ := db.RootDomain(raw)
	if root == "" {
		var err error
		root, err = db.NormalizeAssetDomain(raw)
		if err != nil {
			return ""
		}
	}
	return strings.ToLower(root)
}

func newerIssuance(next, prev discoveryHost) bool {
	if next.ObservedAt == nil {
		return false
	}
	return prev.ObservedAt == nil || next.ObservedAt.After(*prev.ObservedAt)
}

func formatDiscoveryTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func mapValues(in map[string]discoveryHost) []discoveryHost {
	out := make([]discoveryHost, 0, len(in))
	for _, item := range in {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

func limitDiscoveryHosts(in []discoveryHost) []discoveryHost {
	if len(in) > discoveryHostLimit {
		return in[:discoveryHostLimit]
	}
	return in
}

func compactBody(body []byte) string {
	text := strings.Join(strings.Fields(string(body)), " ")
	if len(text) > 240 {
		return text[:240] + "…"
	}
	return text
}

func discoveryRawID(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	return strings.Trim(strings.TrimSpace(string(raw)), `"`)
}
