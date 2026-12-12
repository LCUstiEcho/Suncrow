package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/cdn"
	"github.com/LCUstiEcho/suncrow/scan/edge"
	"golang.org/x/sync/errgroup"
)

const (
	cdnPreflightPositiveTTL = 12 * time.Hour
	cdnPreflightNegativeTTL = 2 * time.Hour
	cdnPreflightMaxHosts    = 192
	cdnPreflightWorkers     = 12
)

// CDNPreflightRow is the cached DNS classification for one hostname.
type CDNPreflightRow struct {
	Host      string    `json:"host"`
	CNAME     string    `json:"cname,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	Source    string    `json:"source"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// NormalizePreflightHost reduces a target/URL/asset key to a DNS hostname.
func NormalizePreflightHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			raw = u.Hostname()
		}
	}
	raw = strings.TrimSpace(strings.SplitN(raw, "/", 2)[0])
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.TrimSuffix(strings.ToLower(raw), ".")
	if raw == "" || net.ParseIP(raw) != nil {
		return ""
	}
	return raw
}

func uniquePreflightHosts(hosts []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		host := NormalizePreflightHost(raw)
		if host == "" || seen[host] {
			continue
		}
		seen[host] = true
		out = append(out, host)
		if len(out) >= cdnPreflightMaxHosts {
			break
		}
	}
	return out
}

func (s *ScanStore) cachedCDNPreflight(hosts []string) (map[string]CDNPreflightRow, error) {
	out := map[string]CDNPreflightRow{}
	if len(hosts) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT host, cname, provider, source, checked_at, expires_at
FROM asset_cdn_preflight
WHERE host = ANY($1::text[]) AND expires_at > now()`, marshalStringArray(hosts))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row CDNPreflightRow
		if err := rows.Scan(&row.Host, &row.CNAME, &row.Provider, &row.Source,
			&row.CheckedAt, &row.ExpiresAt); err != nil {
			return nil, err
		}
		out[row.Host] = row
	}
	return out, rows.Err()
}

func (s *ScanStore) saveCDNPreflight(rows []CDNPreflightRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, row := range rows {
		if _, err := tx.Exec(`
INSERT INTO asset_cdn_preflight(host, cname, provider, source, checked_at, expires_at)
VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT (host) DO UPDATE
SET cname=EXCLUDED.cname, provider=EXCLUDED.provider, source=EXCLUDED.source,
    checked_at=EXCLUDED.checked_at, expires_at=EXCLUDED.expires_at`,
			row.Host, row.CNAME, row.Provider, row.Source, row.CheckedAt, row.ExpiresAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PreflightCDNHosts resolves and caches CNAME classifications for hosts that
// are missing or expired. Lookup failures are intentionally not fatal: the
// scan continues and the existing asset-based skip filter still applies.
func (s *ScanStore) PreflightCDNHosts(ctx context.Context, hosts []string) error {
	hosts = uniquePreflightHosts(hosts)
	if len(hosts) == 0 {
		return nil
	}
	cached, err := s.cachedCDNPreflight(hosts)
	if err != nil {
		return err
	}
	missing := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if _, ok := cached[host]; !ok {
			missing = append(missing, host)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	detector := cdn.Detector{}
	var mu sync.Mutex
	rows := make([]CDNPreflightRow, 0, len(missing))
	now := time.Now().UTC()
	g, groupCtx := errgroup.WithContext(ctx)
	g.SetLimit(cdnPreflightWorkers)
	for _, host := range missing {
		host := host
		g.Go(func() error {
			lookupCtx, cancel := context.WithTimeout(groupCtx, cdn.ResolveTimeout)
			defer cancel()
			result, err := detector.Detect(lookupCtx, host)
			if err != nil {
				return nil
			}
			ttl := cdnPreflightNegativeTTL
			if result.Detected() {
				ttl = cdnPreflightPositiveTTL
			}
			mu.Lock()
			rows = append(rows, CDNPreflightRow{
				Host: host, CNAME: result.CNAME, Provider: result.Provider,
				Source: "dns-cname", CheckedAt: now, ExpiresAt: now.Add(ttl),
			})
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return s.saveCDNPreflight(rows)
}

// cdnSkipTargetsTx returns targets with a fresh positive preflight result plus
// the evidence needed to explain the skip.
func cdnSkipTargetsTx(tx *sql.Tx, targets []string) (map[string]CDNPreflightRow, error) {
	out := map[string]CDNPreflightRow{}
	if len(targets) == 0 {
		return out, nil
	}
	txRows, err := tx.Query(`
SELECT host, cname, provider, source, checked_at, expires_at
FROM asset_cdn_preflight
WHERE host = ANY($1::text[]) AND provider <> '' AND expires_at > now()`, marshalStringArray(targets))
	if err != nil {
		return nil, err
	}
	defer txRows.Close()
	for txRows.Next() {
		var row CDNPreflightRow
		if err := txRows.Scan(&row.Host, &row.CNAME, &row.Provider, &row.Source,
			&row.CheckedAt, &row.ExpiresAt); err != nil {
			return nil, err
		}
		out[row.Host] = row
	}
	return out, txRows.Err()
}

// preflightJobScope warms the cache for the scope's domain targets before the
// first work item is created. It is best-effort and never blocks job start on a
// DNS failure.
func (s *ScanStore) preflightJobScope(jobID int64) {
	var raw []byte
	if err := s.db.QueryRow(`SELECT scope_snapshot FROM scan_jobs WHERE id=$1`, jobID).Scan(&raw); err != nil {
		return
	}
	scope, err := scan.ParseScope(raw)
	if err != nil {
		return
	}
	hosts := append([]string(nil), scope.RootDomains...)
	hosts = append(hosts, scope.Subdomains...)
	for _, rawURL := range scope.URLs {
		hosts = append(hosts, rawURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.PreflightCDNHosts(ctx, hosts); err != nil {
		slog.Warn("scan cdn preflight failed", "job", jobID, "error", err)
	}
}

// preflightResultBatch annotates batch assets with a fresh CNAME provider and
// stores the same annotation in the observation payload so the evidence is
// queryable later. The original record hash is cleared so the ingestion path
// recomputes it over the enriched payload.
func (s *ScanStore) preflightResultBatch(batch scan.ScanResultBatch) scan.ScanResultBatch {
	var hosts []string
	payloads := make([]*scan.ObservationPayload, len(batch.Observations))
	for i, obs := range batch.Observations {
		if len(obs.Data) == 0 {
			hosts = append(hosts, obs.AssetKey)
			continue
		}
		var payload scan.ObservationPayload
		if err := json.Unmarshal(obs.Data, &payload); err != nil {
			continue
		}
		payloads[i] = &payload
		if payload.Asset == nil {
			hosts = append(hosts, obs.AssetKey)
			continue
		}
		hosts = append(hosts, payload.Asset.Domain, payload.Asset.URL, obs.AssetKey)
	}
	hosts = uniquePreflightHosts(hosts)
	if len(hosts) == 0 {
		return batch
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.PreflightCDNHosts(ctx, hosts); err != nil {
		slog.Warn("scan batch cdn preflight failed", "error", err)
	}
	cached, err := s.cachedCDNPreflight(hosts)
	if err != nil {
		return batch
	}
	for i := range batch.Observations {
		payload := payloads[i]
		if payload == nil || payload.Asset == nil {
			continue
		}
		if strings.TrimSpace(payload.CDNName) != "" {
			continue
		}
		var provider string
		for _, candidate := range []string{payload.Asset.Domain, payload.Asset.URL, batch.Observations[i].AssetKey} {
			if row, ok := cached[NormalizePreflightHost(candidate)]; ok && row.Provider != "" {
				provider = row.Provider
				break
			}
		}
		if provider == "" {
			continue
		}
		payload.CDNName = provider
		evidence := edge.FromProvider(provider)
		payload.Tags = mergePreflightTags(payload.Tags, evidence.Tags())
		if !evidence.Empty() {
			payload.EdgeEvidence = &evidence
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			continue
		}
		batch.Observations[i].Data = raw
		batch.Observations[i].RecordHash = ""
	}
	return batch
}

func mergePreflightTags(existing, extra []string) []string {
	seen := make(map[string]bool, len(existing)+len(extra))
	out := make([]string, 0, len(existing)+len(extra))
	for _, values := range [][]string{existing, extra} {
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" && !seen[value] {
				seen[value] = true
				out = append(out, value)
			}
		}
	}
	return out
}
