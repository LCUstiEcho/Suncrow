package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ErrAccessTargetMismatch means the host/port does not belong to the asset.
// It is deliberately distinct from "asset not found": the HTTP layer maps both
// to 422, but tests and audit can tell them apart.
var ErrAccessTargetMismatch = errors.New("target does not match asset")

type targetAsset struct {
	id           int64
	companyID    sql.NullInt64
	typ          string
	domain       string
	rootDomain   string
	ip           string
	cSegment     string
	port         sql.NullInt64
	boundDomains []string
	openPorts    []map[string]any
	url          string
}

func normalizeTargetHost(raw string) string {
	host := strings.TrimSpace(strings.ToLower(raw))
	host = strings.TrimSuffix(host, ".")
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return host
}

func hostFromAssetURL(raw string) (string, int) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", 0
	}
	host := normalizeTargetHost(u.Hostname())
	port := 0
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
			port = n
		}
	} else {
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = 80
		case "https":
			port = 443
		}
	}
	return host, port
}

func domainMatchesTarget(host, candidate string) bool {
	candidate = normalizeTargetHost(candidate)
	if candidate == "" {
		return false
	}
	return host == candidate || strings.HasSuffix(host, "."+candidate)
}

func (a targetAsset) hostMatches(host string) bool {
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if normalizeTargetHost(a.ip) == host {
			return true
		}
		if cidr := strings.TrimSpace(a.cSegment); cidr != "" {
			if _, network, err := net.ParseCIDR(cidr); err == nil && network.Contains(ip) {
				return true
			}
		}
		for _, bound := range a.boundDomains {
			if normalizeTargetHost(bound) == host {
				return true
			}
		}
		return false
	}
	if normalizeTargetHost(a.domain) == host {
		return true
	}
	if a.typ == "root_domain" && domainMatchesTarget(host, a.domain) {
		return true
	}
	if a.typ == "root_domain" && domainMatchesTarget(host, a.rootDomain) {
		return true
	}
	for _, bound := range a.boundDomains {
		if normalizeTargetHost(bound) == host {
			return true
		}
	}
	assetHost, _ := hostFromAssetURL(a.url)
	if assetHost != "" && host == assetHost {
		return true
	}
	return false
}

func (a targetAsset) portMatches(port int, allowUnlisted bool) bool {
	if port <= 0 {
		return true
	}
	if a.port.Valid {
		return int(a.port.Int64) == port
	}
	for _, entry := range a.openPorts {
		switch v := entry["port"].(type) {
		case float64:
			if int(v) == port {
				return true
			}
		case int:
			if v == port {
				return true
			}
		case json.Number:
			if n, err := v.Int64(); err == nil && int(n) == port {
				return true
			}
		case string:
			if n, err := strconv.Atoi(v); err == nil && n == port {
				return true
			}
		}
	}
	if len(a.openPorts) > 0 {
		return false
	}
	if _, assetPort := hostFromAssetURL(a.url); assetPort > 0 {
		return assetPort == port
	}
	if port == 80 || port == 443 {
		return true
	}
	return allowUnlisted
}

// AssetMatchesTarget answers whether host/port belongs to the asset. It does
// not resolve DNS and does not decide task/authorization scope.
func (d *DB) AssetMatchesTarget(assetID int64, host string, port int, allowUnlisted bool) (bool, error) {
	if assetID <= 0 {
		return false, sql.ErrNoRows
	}
	var a targetAsset
	var boundRaw, portsRaw string
	err := d.QueryRow(`
SELECT id, company_id, type, COALESCE(domain,''), COALESCE(root_domain,''),
       COALESCE(ip,''), COALESCE(c_segment::text,''), port,
       COALESCE(to_json(bound_domains)::text,'[]'),
       COALESCE(to_json(open_ports)::text,'[]'), COALESCE(url,'')
FROM assets WHERE id=$1`, assetID).Scan(
		&a.id, &a.companyID, &a.typ, &a.domain, &a.rootDomain,
		&a.ip, &a.cSegment, &a.port, &boundRaw, &portsRaw, &a.url,
	)
	if err != nil {
		return false, err
	}
	if boundRaw != "" {
		if err := json.Unmarshal([]byte(boundRaw), &a.boundDomains); err != nil {
			return false, fmt.Errorf("decode asset %d bound_domains: %w", assetID, err)
		}
	}
	if portsRaw != "" {
		if err := json.Unmarshal([]byte(portsRaw), &a.openPorts); err != nil {
			return false, fmt.Errorf("decode asset %d open_ports: %w", assetID, err)
		}
	}
	host = normalizeTargetHost(host)
	if !a.hostMatches(host) || !a.portMatches(port, allowUnlisted) {
		return false, nil
	}
	return true, nil
}

// AssetCompany returns the asset's owning company, or 0 when unassigned.
func (d *DB) AssetCompany(assetID int64) (int64, error) {
	var company sql.NullInt64
	if err := d.QueryRow(`SELECT company_id FROM assets WHERE id=$1`, assetID).Scan(&company); err != nil {
		return 0, err
	}
	if !company.Valid {
		return 0, nil
	}
	return company.Int64, nil
}

// AssetTargetHost returns a usable authorization host for a C2 session. It
// prefers a dotted domain, then an IP; short hostnames are not used.
func (d *DB) AssetTargetHost(assetID int64) (string, error) {
	var domain, ip, assetURL string
	if err := d.QueryRow(`
SELECT COALESCE(domain,''), COALESCE(ip,''), COALESCE(url,'')
FROM assets WHERE id=$1`, assetID).Scan(&domain, &ip, &assetURL); err != nil {
		return "", err
	}
	for _, candidate := range []string{domain, hostFromAssetURLOnly(assetURL), ip} {
		candidate = normalizeTargetHost(candidate)
		if candidate != "" && (strings.Contains(candidate, ".") || net.ParseIP(candidate) != nil) {
			return candidate, nil
		}
	}
	return "", nil
}

func hostFromAssetURLOnly(raw string) string {
	host, _ := hostFromAssetURL(raw)
	return host
}
